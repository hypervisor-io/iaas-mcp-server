package tools_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

type routeToolRequest struct {
	method, path string
	body         map[string]any
}
type routeToolMock struct {
	mu       sync.Mutex
	requests []routeToolRequest
	status   int
	reason   string
}

func (mock *routeToolMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
		http.Error(w, "missing bearer", http.StatusUnauthorized)
		return
	}
	if r.Header.Get("Accept") != "application/json" {
		http.Error(w, "missing accept", http.StatusBadRequest)
		return
	}
	data, _ := io.ReadAll(r.Body)
	var body map[string]any
	if len(data) != 0 {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "missing content type", http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(data, &body); err != nil {
			http.Error(w, "bad JSON", http.StatusBadRequest)
			return
		}
	}
	mock.mu.Lock()
	mock.requests = append(mock.requests, routeToolRequest{method: r.Method, path: r.URL.Path, body: body})
	status, reason := mock.status, mock.reason
	mock.mu.Unlock()
	if status != 0 {
		writeJSON(w, status, map[string]any{"success": false, "reason": reason, "message": "Routing refused.", "errors": map[string]any{"destination_cidr": []string{"Choose another destination."}}})
		return
	}
	table := map[string]any{"id": "table-1", "vpc_id": "vpc-1", "name": "Application routes", "is_main": false, "sync_state": "pending", "revision": float64(3), "routes": []any{}}
	if name, ok := body["name"].(string); ok {
		table["name"] = name
	}
	path := r.URL.Path
	switch {
	case strings.HasSuffix(path, "/effective-routes"):
		writeJSON(w, 200, map[string]any{"success": true, "effective_routes": map[string]any{"subnet_id": "subnet-1", "route_table_id": "table-1", "sync_state": "pending", "revision": 3, "routes": []any{map[string]any{"destination_cidr": "0.0.0.0/0", "target_type": "unreachable", "target_id": nil, "origin": "implicit"}}}})
	case strings.Contains(path, "/subnets/") || strings.HasSuffix(path, "/route-table"):
		var association any = "table-1"
		if r.Method == http.MethodDelete {
			association = nil
		}
		writeJSON(w, 200, map[string]any{"success": true, "subnet": map[string]any{"id": "subnet-1", "vpc_id": "vpc-1", "route_table_id": association}})
	case strings.HasSuffix(path, "/routes") && r.Method == http.MethodPost:
		route := map[string]any{"id": "route-1", "route_table_id": "table-1"}
		for key, value := range body {
			route[key] = value
		}
		writeJSON(w, 200, map[string]any{"success": true, "route": route})
	case r.Method == http.MethodDelete:
		writeJSON(w, 200, map[string]any{"success": true})
	case strings.HasSuffix(path, "/route-tables") && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"success": true, "route_tables": []any{table}})
	default:
		writeJSON(w, 200, map[string]any{"success": true, "route_table": table})
	}
}
func (mock *routeToolMock) last(t *testing.T) routeToolRequest {
	t.Helper()
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.requests) == 0 {
		t.Fatal("no API request")
	}
	return mock.requests[len(mock.requests)-1]
}
func (mock *routeToolMock) count() int {
	mock.mu.Lock()
	defer mock.mu.Unlock()
	return len(mock.requests)
}

func TestVPCRouteTableTools_AllOperationsUseParentScopedContracts(t *testing.T) {
	mock := &routeToolMock{}
	cs := connectSession(t, mock)
	cases := []struct {
		name, method, path, key string
		args, body              map[string]any
	}{
		{"user.vpc_route_table.list", "GET", "/vpc/vpc-1/route-tables", "route_tables", map[string]any{"vpc_id": "vpc-1"}, nil},
		{"user.vpc_route_table.create", "POST", "/vpc/vpc-1/route-tables", "route_table", map[string]any{"vpc_id": "vpc-1", "name": "Application routes"}, map[string]any{"name": "Application routes"}},
		{"user.vpc_route_table.get", "GET", "/vpc/vpc-1/route-tables/table-1", "route_table", map[string]any{"vpc_id": "vpc-1", "id": "table-1"}, nil},
		{"user.vpc_route_table.update", "PATCH", "/vpc/vpc-1/route-tables/table-1", "route_table", map[string]any{"vpc_id": "vpc-1", "id": "table-1", "name": "Renamed"}, map[string]any{"name": "Renamed"}},
		{"user.vpc_route.create", "POST", "/vpc/vpc-1/route-tables/table-1/routes", "route", map[string]any{"vpc_id": "vpc-1", "route_table_id": "table-1", "destination_cidr": "0.0.0.0/0", "target_type": "blackhole", "target_id": nil}, map[string]any{"destination_cidr": "0.0.0.0/0", "target_type": "blackhole", "target_id": nil}},
		{"user.vpc_route.delete", "DELETE", "/vpc/vpc-1/route-tables/table-1/routes/route-1", "deleted", map[string]any{"vpc_id": "vpc-1", "route_table_id": "table-1", "id": "route-1", "confirm": true}, nil},
		{"user.vpc_route_table.associate_subnet", "PUT", "/vpc/vpc-1/route-tables/table-1/subnets/subnet-1", "subnet", map[string]any{"vpc_id": "vpc-1", "route_table_id": "table-1", "subnet_id": "subnet-1"}, nil},
		{"user.vpc_route_table.disassociate_subnet", "DELETE", "/vpc/vpc-1/subnet/subnet-1/route-table", "subnet", map[string]any{"vpc_id": "vpc-1", "subnet_id": "subnet-1", "confirm": true}, nil},
		{"user.vpc_subnet.effective_routes", "GET", "/vpc/vpc-1/subnet/subnet-1/effective-routes", "effective_routes", map[string]any{"vpc_id": "vpc-1", "subnet_id": "subnet-1"}, nil},
		{"user.vpc_route_table.delete", "DELETE", "/vpc/vpc-1/route-tables/table-1", "deleted", map[string]any{"vpc_id": "vpc-1", "id": "table-1", "confirm": true}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := mock.count()
			res := callTool(t, cs, tc.name, tc.args)
			if res.IsError {
				t.Fatalf("tool error: %s", resultText(t, res))
			}
			var output map[string]any
			unmarshalResult(t, res, &output)
			if _, ok := output[tc.key]; !ok {
				t.Fatalf("missing result key %s: %#v", tc.key, output)
			}
			request := mock.last(t)
			if request.method != tc.method || request.path != tc.path || !reflect.DeepEqual(request.body, tc.body) {
				t.Fatalf("request %#v; want %s %s body %#v", request, tc.method, tc.path, tc.body)
			}
			if mock.count() != before+1 {
				t.Fatal("routing mutations must not poll or replay accepted pending state")
			}
			if tc.key == "route_table" {
				table := output[tc.key].(map[string]any)
				if table["sync_state"] != "pending" || table["revision"] != float64(3) {
					t.Fatalf("lost desired sync state: %#v", table)
				}
			}
			if tc.key == "effective_routes" {
				effective := output[tc.key].(map[string]any)
				route := effective["routes"].([]any)[0].(map[string]any)
				if route["target_type"] != "unreachable" || route["target_id"] != nil {
					t.Fatalf("lost implicit default: %#v", route)
				}
			}
			if tc.name == "user.vpc_route_table.disassociate_subnet" && output["subnet"].(map[string]any)["route_table_id"] != nil {
				t.Fatal("disassociation must return null main inheritance")
			}
		})
	}
}

func TestVPCRouteTableTools_TargetTypesAndDestructiveConfirm(t *testing.T) {
	mock := &routeToolMock{}
	cs := connectSession(t, mock)
	for _, kind := range []string{"natgw", "vpn", "instance"} {
		res := callTool(t, cs, "user.vpc_route.create", map[string]any{"vpc_id": "vpc-1", "route_table_id": "table-1", "destination_cidr": "192.0.2.0/24", "target_type": kind, "target_id": "target-1"})
		var out tools.VPCRouteResult
		unmarshalResult(t, res, &out)
		if out.Route["target_id"] != "target-1" || mock.last(t).body["target_id"] != "target-1" {
			t.Fatalf("lost %s target: %#v", kind, out)
		}
	}
	for name, args := range map[string]map[string]any{
		"user.vpc_route_table.delete":              {"vpc_id": "vpc-1", "id": "table-1"},
		"user.vpc_route.delete":                    {"vpc_id": "vpc-1", "route_table_id": "table-1", "id": "route-1"},
		"user.vpc_route_table.disassociate_subnet": {"vpc_id": "vpc-1", "subnet_id": "subnet-1"},
	} {
		before := mock.count()
		res := callTool(t, cs, name, args)
		if !res.IsError || !strings.Contains(resultText(t, res), "confirm") || mock.count() != before {
			t.Fatalf("missing no-request confirm gate for %s: %s", name, resultText(t, res))
		}
	}
}

func TestVPCRouteTableTools_ValidationNeverSendsInvalidMutation(t *testing.T) {
	mock := &routeToolMock{}
	cs := connectSession(t, mock)
	invalid := []map[string]any{
		{"destination_cidr": "10.0.0.1/24", "target_type": "blackhole"},
		{"destination_cidr": "::/0", "target_type": "blackhole"},
		{"destination_cidr": "0.0.0.0/00", "target_type": "blackhole"},
		{"destination_cidr": "0.0.0.0/0", "target_type": "blackhole", "target_id": "target-1"},
		{"destination_cidr": "0.0.0.0/0", "target_type": "instance"},
		{"destination_cidr": "0.0.0.0/0", "target_type": "unreachable"},
	}
	for _, args := range invalid {
		args["vpc_id"], args["route_table_id"] = "vpc-1", "table-1"
		res := callTool(t, cs, "user.vpc_route.create", args)
		if !res.IsError {
			t.Fatalf("accepted invalid input: %#v", args)
		}
	}
	for _, name := range []string{"", strings.Repeat("x", 101)} {
		if res := callTool(t, cs, "user.vpc_route_table.create", map[string]any{"vpc_id": "vpc-1", "name": name}); !res.IsError {
			t.Fatal("accepted invalid name")
		}
	}
	if res := callTool(t, cs, "user.vpc_route_table.get", map[string]any{"vpc_id": "../other", "id": "table-1"}); !res.IsError {
		t.Fatal("accepted parent path traversal")
	}
	if mock.count() != 0 {
		t.Fatalf("invalid inputs made %d API calls", mock.count())
	}
	res := callTool(t, cs, "user.vpc_route_table.create", map[string]any{"vpc_id": "vpc-1", "name": strings.Repeat("界", 100)})
	if res.IsError || mock.count() != 1 {
		t.Fatalf("valid 100-character control failed: %s", resultText(t, res))
	}
}

func TestVPCRouteTableTools_RefusalsPreserveReasonAndNeverReplay(t *testing.T) {
	cases := []struct {
		status int
		reason string
	}{
		{404, "not_found"}, {409, "vpc_route_tables_unavailable"},
		{422, "route_overlaps_vpc"}, {422, "route_overlaps_vpn"}, {422, "route_target_source_check"},
		{422, "route_target_not_attached"}, {422, "route_duplicate"}, {422, "route_target_invalid"}, {422, "route_destination_invalid"},
		{403, "insufficient_permissions"},
	}
	for _, tc := range cases {
		t.Run(tc.reason, func(t *testing.T) {
			mock := &routeToolMock{status: tc.status, reason: tc.reason}
			cs := connectSession(t, mock)
			res := callTool(t, cs, "user.vpc_route.create", map[string]any{"vpc_id": "vpc-1", "route_table_id": "table-1", "destination_cidr": "0.0.0.0/0", "target_type": "blackhole"})
			if !res.IsError || !strings.Contains(resultText(t, res), tc.reason) || mock.count() != 1 {
				t.Fatalf("lost typed refusal or replayed: %s requests=%d", resultText(t, res), mock.count())
			}
		})
	}
}

func TestVPCRouteTableToolsAcceptance(t *testing.T) {
	t.Skip("Requires an explicitly authorized test account and location; no live API calls in unit tests.")
}
