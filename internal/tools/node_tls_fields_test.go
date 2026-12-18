package tools_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

// NODE-TLS-352: the admin node payload gains tls_rotated_at, tls_expires_at and
// signature_enforced (ISO 8601 strings or null, boolean or null). The node tools
// pass every field through; nothing is dropped or coerced, null stays null.
func TestAdminHypervisorTLSFieldsPassthrough(t *testing.T) {
	want := map[string]any{
		"tls_rotated_at":     "2026-12-01T10:00:00.000000Z",
		"tls_expires_at":     "2027-03-01T08:30:00.000000Z",
		"signature_enforced": true,
	}
	for _, tc := range []struct {
		name, tool, path string
		list             bool
		fields           map[string]any
	}{
		{"get", "admin.hypervisor.get", "/v1/hypervisor/hv-1", false, want},
		{"list", "admin.hypervisor.list", "/v1/hypervisors", true, want},
		{"get_null", "admin.hypervisor.get", "/v1/hypervisor/hv-1", false, map[string]any{"tls_rotated_at": nil, "tls_expires_at": nil, "signature_enforced": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := map[string]any{"id": "hv-1"}
			for k, v := range tc.fields {
				item[k] = v
			}
			cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if tc.list {
					writeJSON(w, 200, map[string]any{"success": true, "data": []any{item}, "meta": map[string]any{"current_page": 1, "last_page": 1}})
				} else {
					writeJSON(w, 200, map[string]any{"success": true, "data": item})
				}
			}))
			args := map[string]any{}
			if !tc.list {
				args["id"] = "hv-1"
			}
			res := callTool(t, cs, tc.tool, args)
			if res.IsError {
				t.Fatalf("read failed: %s", resultText(t, res))
			}
			raw, _ := json.Marshal(res.StructuredContent)
			var out map[string]any
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if tc.list {
				got = out["items"].([]any)[0].(map[string]any)
			} else {
				// the admin API answers {success, data: {...}}; the tool hands the body through whole
				got = out["item"].(map[string]any)["data"].(map[string]any)
			}
			for k, v := range tc.fields {
				gv, ok := got[k]
				if !ok || !reflect.DeepEqual(gv, v) {
					t.Fatalf("%s lost or coerced: got %#v (present=%v), want %#v", k, gv, ok, v)
				}
			}
		})
	}
}
