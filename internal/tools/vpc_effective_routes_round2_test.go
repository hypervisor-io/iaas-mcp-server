package tools_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestVPCEffectiveRoutesMissingMainPreservesNotFoundWithoutRepair(t *testing.T) {
	requests := 0
	cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodGet || r.URL.Path != "/vpc/v/subnet/s/effective-routes" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "reason": "not_found", "message": "Not found."})
	}))
	res := callTool(t, cs, "user.vpc_subnet.effective_routes", map[string]any{"vpc_id": "v", "subnet_id": "s"})
	if !res.IsError || !strings.Contains(resultText(t, res), "not_found") || requests != 1 {
		t.Fatalf("lost missing-table refusal or attempted repair: %s requests=%d", resultText(t, res), requests)
	}
}
