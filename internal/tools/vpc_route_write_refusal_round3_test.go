package tools_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestVPCRoutingEveryWritePreservesGatewayProofRefusal(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"user.vpc_route_table.create", map[string]any{"vpc_id": "v", "name": "Routes"}},
		{"user.vpc_route_table.update", map[string]any{"vpc_id": "v", "id": "t", "name": "Routes"}},
		{"user.vpc_route_table.delete", map[string]any{"vpc_id": "v", "id": "t", "confirm": true}},
		{"user.vpc_route.create", map[string]any{"vpc_id": "v", "route_table_id": "t", "destination_cidr": "0.0.0.0/0", "target_type": "blackhole"}},
		{"user.vpc_route.delete", map[string]any{"vpc_id": "v", "route_table_id": "t", "id": "r", "confirm": true}},
		{"user.vpc_route_table.associate_subnet", map[string]any{"vpc_id": "v", "route_table_id": "t", "subnet_id": "s"}},
		{"user.vpc_route_table.disassociate_subnet", map[string]any{"vpc_id": "v", "subnet_id": "s", "confirm": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				writeJSON(w, http.StatusConflict, map[string]any{"success": false, "reason": "vpc_route_tables_unavailable", "message": "Custom routing is currently unavailable for this VPC."})
			}))
			res := callTool(t, cs, tc.name, tc.args)
			if !res.IsError || !strings.Contains(resultText(t, res), "vpc_route_tables_unavailable") || calls != 1 {
				t.Fatalf("lost typed refusal or replayed: calls=%d result=%s", calls, resultText(t, res))
			}
		})
	}
}
