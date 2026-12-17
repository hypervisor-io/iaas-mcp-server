package tools_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func TestAdminHypervisorDeletionCapabilityPassthrough(t *testing.T) {
	for _, tc := range []struct {
		name, tool, path string
		list             bool
	}{
		{"list", "admin.hypervisor.list", "/v1/hypervisors", true},
		{"get", "admin.hypervisor.get", "/v1/hypervisor/hv-1", false},
		{"group", "admin.hypervisor_group.hypervisors", "/v1/hypervisor/group/hv-1/hypervisors", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			system := map[string]any{"backup_deletion_fence": true, "uname": "Linux", "os": "Debian"}
			item := map[string]any{"id": "hv-1", "system": system}
			cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if tc.name == "group" {
					writeJSON(w, 200, []any{item})
				} else if tc.list {
					writeJSON(w, 200, map[string]any{"data": []any{item}, "current_page": 1, "last_page": 1})
				} else {
					writeJSON(w, 200, item)
				}
			}))
			args := map[string]any{}
			if tc.name != "list" {
				args["id"] = "hv-1"
			}
			res := callTool(t, cs, tc.tool, args)
			if res.IsError {
				t.Fatalf("read failed: %s", resultText(t, res))
			}
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var out map[string]any
			if err = json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if tc.list {
				got = out["items"].([]any)[0].(map[string]any)
			} else {
				got = out["item"].(map[string]any)
			}
			if !reflect.DeepEqual(got["system"], system) {
				t.Fatalf("system metadata lost or coerced: %#v", got)
			}
		})
	}
}
