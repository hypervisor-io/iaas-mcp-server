package tools_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestRestoreAndStorageRefusalsCarryMessageAndHint(t *testing.T) {
	cases := []struct {
		tool, reason, message, hint string
		status                      int
		args                        map[string]any
	}{
		{"user.managed_database.restore_pitr", "target_time_out_of_range",
			"Nearest times that can be restored: 2026-05-21T10:00:00+00:00 before it and 2026-05-21T16:00:00+00:00 after it.",
			"let the user choose", http.StatusUnprocessableEntity,
			map[string]any{"id": "d1", "target_time": "2026-05-21T12:00:00Z", "confirm": true}},
		{"user.s3_bucket.delete", "needed_by_backups",
			"This bucket holds backups of deleted databases, so it was not deleted.",
			"user.deleted_database_backup.list", http.StatusConflict, map[string]any{"id": "b1", "confirm": true}},
		{"user.s3_access_key.delete", "needed_by_backups",
			"Backups of deleted databases are still reached with this access key, so it was not deleted.",
			"ask the user first", http.StatusConflict, map[string]any{"id": "k1", "confirm": true}},
	}
	for _, tc := range cases {
		cs := connectProductionClientSession(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, tc.status, map[string]any{"success": false, "reason": tc.reason, "message": tc.message})
		}))
		res := callTool(t, cs, tc.tool, tc.args)
		if !res.IsError {
			t.Fatalf("%s: want an error", tc.tool)
		}
		text := resultText(t, res)
		for _, want := range []string{tc.message, tc.hint, tc.reason} {
			if !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
				t.Errorf("%s: %q lacks %q", tc.tool, text, want)
			}
		}
	}
}

func TestDBBackupPolicyPitrWarningPassesThrough(t *testing.T) {
	const warning = "Incremental backups are off: a MySQL or MariaDB database can be restored only up to its last full backup."
	policy := map[string]any{"id": "p1", "name": "p", "pitr_warning": warning}
	cs := connectProductionClientSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/db-backup-policies") && r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"current_page": 1, "last_page": 1, "data": []any{policy}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "policy": policy})
	}))
	for tool, args := range map[string]map[string]any{
		"user.db_backup_policy.get":    {"id": "p1"},
		"user.db_backup_policy.list":   {},
		"user.db_backup_policy.update": {"id": "p1", "name": "p"},
		"user.db_backup_policy.create": {"name": "p", "s3_endpoint": "e", "s3_bucket": "b", "s3_region": "r",
			"s3_access_key": "a", "s3_secret_key": "s", "full_backup_frequency": "daily", "full_backup_time": "01:00",
			"incremental_frequency": "none", "retention_full_count": 1, "retention_incremental_days": 1, "retention_pitr_hours": 1},
	} {
		res := callTool(t, cs, tool, args)
		if res.IsError || !strings.Contains(resultText(t, res), warning) {
			t.Errorf("%s: %q lacks pitr_warning", tool, resultText(t, res))
		}
	}
}
