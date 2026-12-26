package tools_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

func TestVPCSubnetTools_RouteTableAssociationOmittedSetAndExplicitNull(t *testing.T) {
	var seen []map[string]any
	cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != "GET" {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("body decode: %v", err)
			}
			seen = append(seen, body)
		}
		association, present := body["route_table_id"]
		if !present {
			association = "preserved-table"
		}
		writeJSON(w, 200, map[string]any{"success": true, "subnet": map[string]any{"id": "subnet-1", "name": "Application", "route_table_id": association}})
	}))
	for _, operation := range []string{"create", "update"} {
		for _, mode := range []string{"omit", "set", "clear"} {
			t.Run(operation+"/"+mode, func(t *testing.T) {
				args := map[string]any{"vpc_id": "vpc-1"}
				if operation == "create" {
					args["cidr"] = "10.0.1.0/24"
				} else {
					args["id"] = "subnet-1"
				}
				switch mode {
				case "omit":
					args["name"] = "Application"
				case "set":
					args["route_table_id"] = "table-1"
				case "clear":
					args["route_table_id"] = nil
				}
				res := callTool(t, cs, "user.vpc_subnet."+operation, args)
				var out tools.VPCSubnetResult
				unmarshalResult(t, res, &out)
				body := seen[len(seen)-1]
				value, present := body["route_table_id"]
				if mode == "omit" && present {
					t.Fatalf("omission must preserve association: %#v", body)
				}
				if mode == "set" && (!present || value != "table-1" || out.Subnet["route_table_id"] != "table-1") {
					t.Fatalf("set association lost: %#v %#v", body, out)
				}
				if mode == "clear" && (!present || value != nil || out.Subnet["route_table_id"] != nil) {
					t.Fatalf("explicit null lost: %#v %#v", body, out)
				}
				if operation == "update" && mode != "omit" {
					if _, exists := body["name"]; exists {
						t.Fatalf("association-only update sent name: %#v", body)
					}
				}
			})
		}
	}
}

func TestVPCSubnetTools_AssociationRefusalsAndEmptyUpdate(t *testing.T) {
	calls := 0
	cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, 409, map[string]any{"success": false, "reason": "vpc_route_tables_unavailable", "message": "Custom routing is unavailable."})
	}))
	res := callTool(t, cs, "user.vpc_subnet.update", map[string]any{"vpc_id": "vpc-1", "id": "subnet-1"})
	if !res.IsError || calls != 0 {
		t.Fatal("empty update must fail without an API request")
	}
	res = callTool(t, cs, "user.vpc_subnet.update", map[string]any{"vpc_id": "vpc-1", "id": "subnet-1", "route_table_id": nil})
	if !res.IsError || !strings.Contains(resultText(t, res), "vpc_route_tables_unavailable") || calls != 1 {
		t.Fatalf("association refusal lost: %s calls=%d", resultText(t, res), calls)
	}
}
