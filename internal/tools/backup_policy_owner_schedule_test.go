package tools_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

func TestInstanceBackupPolicyOwnerLocalSchedulePassthrough(t *testing.T) {
	for _, tc := range []struct {
		name, frequency, clock string
		day                    any
	}{
		{"subuser_owner_Asia_Kolkata_daily", "daily", "02:00", nil},
		{"subuser_owner_Asia_Kolkata_Monday_UTC_Sunday", "weekly", "02:00", float64(1)},
		{"owner_UTC_weekly_control", "weekly", "20:30", float64(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			policy := map[string]any{"id": "policy", "full_backup_frequency": tc.frequency, "full_backup_time": tc.clock, "full_backup_day": tc.day}
			mux.HandleFunc("GET /backup-policy/{id}", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusOK, map[string]any{"policy": policy})
			})
			writes := 0
			mux.HandleFunc("POST /backup-policies", func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["full_backup_time"] != tc.clock || body["full_backup_day"] != tc.day {
					t.Errorf("owner-local input changed: %v", body)
				}
				writes++
				writeJSON(w, http.StatusOK, map[string]any{"success": true, "policy": policy})
			})
			cs := connectSession(t, mux)
			var shown tools.BackupPolicyResult
			unmarshalResult(t, callTool(t, cs, "user.instance_backup_policy.get", map[string]any{"id": "policy"}), &shown)
			if shown.Policy["full_backup_time"] != tc.clock || shown.Policy["full_backup_day"] != tc.day {
				t.Fatalf("owner-local output changed: %v", shown.Policy)
			}
			input := map[string]any{"name": "schedule", "full_backup_frequency": tc.frequency, "full_backup_time": shown.Policy["full_backup_time"], "max_incremental_chain": 3, "retention_count": 7, "backup_device": "primary"}
			if tc.day != nil {
				input["full_backup_day"] = shown.Policy["full_backup_day"]
			}
			var created tools.BackupPolicyResult
			unmarshalResult(t, callTool(t, cs, "user.instance_backup_policy.create", input), &created)
			if created.Policy["full_backup_time"] != tc.clock || created.Policy["full_backup_day"] != tc.day {
				t.Fatalf("create output changed: %v", created.Policy)
			}
			if writes != 1 {
				t.Fatalf("writes=%d, want 1", writes)
			}
		})
	}
}
