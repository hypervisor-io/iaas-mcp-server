package tools_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestVPCRouteToolsUnavailableReadsPreserveFlagAndRedaction(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/effective-routes"):
			writeJSON(w, 200, map[string]any{"success": true, "available": false, "effective_routes": map[string]any{"route_table_id": "t", "sync_state": "failed", "routes": []any{map[string]any{"target_type": "instance", "target_id": nil}}}})
		case strings.HasSuffix(r.URL.Path, "/route-tables"):
			writeJSON(w, 200, map[string]any{"success": true, "available": false, "route_tables": []any{}})
		default:
			writeJSON(w, 200, map[string]any{"success": true, "available": false, "route_table": map[string]any{"id": "t", "sync_state": "failed", "routes": []any{map[string]any{"id": "r", "target_type": "instance", "target_id": nil}}}})
		}
	})
	cs := connectSession(t, handler)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"user.vpc_route_table.list", map[string]any{"vpc_id": "v"}},
		{"user.vpc_route_table.get", map[string]any{"vpc_id": "v", "id": "t"}},
		{"user.vpc_subnet.effective_routes", map[string]any{"vpc_id": "v", "subnet_id": "s"}},
	} {
		res := callTool(t, cs, tc.name, tc.args)
		if res.IsError {
			t.Fatal(resultText(t, res))
		}
		var out map[string]any
		unmarshalResult(t, res, &out)
		flag, present := out["available"]
		if !present || flag != false {
			t.Fatalf("%s lost false availability: %+v", tc.name, out)
		}
		for _, key := range []string{"route_table", "effective_routes"} {
			if object, ok := out[key].(map[string]any); ok {
				if object["sync_state"] != "failed" {
					t.Fatal(out)
				}
				row := object["routes"].([]any)[0].(map[string]any)
				if id, present := row["target_id"]; !present || id != nil {
					t.Fatalf("lost redaction: %+v", row)
				}
			}
		}
	}
}

func TestVPCRouteToolsRejectMalformedSuccessWithoutInventingObjects(t *testing.T) {
	for _, payload := range []string{`null`, `{}`, `{"success":true}`, `{"success":"true","route_table":{"id":"t"}}`, `{"success":true,"route_table":{}}`, `{"success":true,"route_table":{"id":"t"},"available":"false"}`} {
		t.Run(payload, func(t *testing.T) {
			cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(payload)) }))
			res := callTool(t, cs, "user.vpc_route_table.get", map[string]any{"vpc_id": "v", "id": "t"})
			if !res.IsError {
				t.Fatalf("accepted %s", payload)
			}
		})
	}
	for _, payload := range []string{`{"success":true,"route_tables":[{}]}`, `{"success":true,"route_tables":[null]}`, `{"success":true,"route_tables":null}`} {
		cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(payload)) }))
		if res := callTool(t, cs, "user.vpc_route_table.list", map[string]any{"vpc_id": "v"}); !res.IsError {
			t.Fatalf("accepted %s", payload)
		}
	}
}

func TestVPCRouteToolsRejectDotSegmentsAndBlankTargetsBeforeHTTP(t *testing.T) {
	calls := 0
	cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, 200, map[string]any{"success": true})
	}))
	for _, id := range []string{".", "..", "%2e%2e", " v ", "a/b", "a\\b"} {
		res := callTool(t, cs, "user.vpc_route_table.get", map[string]any{"vpc_id": id, "id": "t"})
		if !res.IsError {
			t.Fatal(id)
		}
	}
	for _, target := range []any{"", " \t", nil} {
		res := callTool(t, cs, "user.vpc_route.create", map[string]any{"vpc_id": "v", "route_table_id": "t", "destination_cidr": "0.0.0.0/0", "target_type": "instance", "target_id": target})
		if !res.IsError {
			t.Fatal(target)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid inputs made %d requests", calls)
	}
}

func TestVPCSubnetInlineRoutingRejectsBlankReferencesBeforeHTTP(t *testing.T) {
	calls := 0
	cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, 200, map[string]any{"success": true})
	}))
	for _, name := range []string{"user.vpc_subnet.create", "user.vpc_subnet.update"} {
		for _, table := range []string{"", " ", "..", "%2e%2e"} {
			res := callTool(t, cs, name, map[string]any{"vpc_id": "v", "id": "s", "cidr": "10.0.1.0/24", "route_table_id": table})
			if !res.IsError {
				t.Fatalf("accepted %s table=%q", name, table)
			}
		}
	}
	if calls != 0 {
		t.Fatalf("invalid inline references made %d calls", calls)
	}
}
