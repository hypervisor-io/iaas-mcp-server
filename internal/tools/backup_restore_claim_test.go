package tools_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRestoreBackupDeletionClaimConnectedTool(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls atomic.Int32
			cs := connectSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/instance/inst-1/backup/backup-1/restore" {
					t.Errorf("unexpected restore request: %s %s", r.Method, r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["target_disk_id"] != "disk-1" {
					t.Errorf("target disk changed: %v %#v", err, body)
				}
				if status == http.StatusConflict {
					writeJSON(w, status, map[string]any{"success": false, "message": "This backup is being deleted and cannot be restored.", "reason": "backup_being_deleted"})
				} else {
					writeJSON(w, status, map[string]any{"success": true, "message": "Backup restore queued successfully."})
				}
			}))
			res := callTool(t, cs, "user.instance.restore_backup", map[string]any{"id": "inst-1", "backup_id": "backup-1", "target_disk_id": "disk-1"})
			if calls.Load() != 1 {
				t.Fatalf("restore dispatch attempts = %d, want 1", calls.Load())
			}
			text := resultText(t, res)
			if status == http.StatusConflict {
				if !res.IsError || !strings.Contains(text, "409") || !strings.Contains(text, "cannot be restored") || !strings.Contains(text, "backup_being_deleted") || strings.Contains(text, "restore queued") {
					t.Fatalf("lost tool refusal: IsError=%v %s", res.IsError, text)
				}
				return
			}
			if res.IsError || !strings.Contains(text, "restore queued") {
				t.Fatalf("queued tool response: IsError=%v %s", res.IsError, text)
			}
			raw, err := json.Marshal(res.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var out map[string]any
			if err := json.Unmarshal(raw, &out); err != nil || out["ok"] != true || out["message"] != "restore queued" {
				t.Fatalf("lost queued action result: %v %#v", err, out)
			}
		})
	}
}
