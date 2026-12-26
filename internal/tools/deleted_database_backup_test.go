package tools_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDeletedDatabaseBackupTools(t *testing.T) {
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /deleted-database-backups", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, "list "+r.URL.RawQuery)
		writeJSON(w, 200, map[string]any{"success": true, "data": []any{map[string]any{"id": "b1", "restorable": true}}, "meta": map[string]any{"current_page": 1, "last_page": 1}})
	})
	mux.HandleFunc("DELETE /deleted-database-backups/{id}", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, "delete "+r.PathValue("id"))
		writeJSON(w, 200, map[string]any{"success": true})
	})
	mux.HandleFunc("POST /deleted-database-backups/{id}/restore-to-new", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["name"] != "n" {
			t.Errorf("body=%v", body)
		}
		seen = append(seen, "restore "+r.PathValue("id"))
		writeJSON(w, 202, map[string]any{"success": true, "data": map[string]any{"managed_database_id": "new", "task_id": "t", "status": "restoring"}})
	})
	cs := connectSession(t, mux)
	res := callTool(t, cs, "user.deleted_database_backup.list", map[string]any{"database_id": "db1"})
	if res.IsError || !strings.Contains(resultText(t, res), "b1") {
		t.Fatalf("list: %s", resultText(t, res))
	}
	res = callTool(t, cs, "user.deleted_database_backup.delete", map[string]any{"id": "b1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "confirm") {
		t.Fatalf("delete without confirm must refuse: %s", resultText(t, res))
	}
	res = callTool(t, cs, "user.deleted_database_backup.delete", map[string]any{"id": "b1", "confirm": true})
	if res.IsError {
		t.Fatalf("delete: %s", resultText(t, res))
	}
	res = callTool(t, cs, "user.deleted_database_backup.restore_to_new", map[string]any{"id": "b1", "name": "n"})
	if res.IsError || !strings.Contains(resultText(t, res), "restoring") {
		t.Fatalf("restore: %s", resultText(t, res))
	}
	want := []string{"list database_id=db1&per_page=100", "delete b1", "restore b1"}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Errorf("seen=%v want=%v", seen, want)
	}
}

func TestManagedDatabaseDeleteBackupsField(t *testing.T) {
	for _, flag := range []bool{false, true} {
		var body string
		gone := false
		mux := http.NewServeMux()
		mux.HandleFunc("DELETE /database/{id}", func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			gone = true
			writeJSON(w, 200, map[string]any{"success": true, "backups": map[string]any{"deleted": true, "remaining": 0}})
		})
		mux.HandleFunc("GET /database/{id}", func(w http.ResponseWriter, r *http.Request) {
			if gone {
				writeJSON(w, 404, map[string]any{"success": false, "reason": "not_found"})
				return
			}
			writeJSON(w, 200, map[string]any{"success": true, "managed_database": map[string]any{"id": "db-1", "status": "active"}})
		})
		cs := connectSession(t, mux)
		in := map[string]any{"id": "db-1", "confirm": true}
		if flag {
			in["delete_backups"] = true
		}
		res := callTool(t, cs, "user.managed_database.delete", in)
		if res.IsError {
			t.Fatalf("flag=%v: %s", flag, resultText(t, res))
		}
		if flag != strings.Contains(body, `"delete_backups":true`) {
			t.Errorf("flag=%v body=%q", flag, body)
		}
		if !strings.Contains(resultText(t, res), `"backups"`) {
			t.Errorf("result lacks backups: %s", resultText(t, res))
		}
	}
}
