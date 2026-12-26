package tools_test

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

func managedDatabaseMock() http.Handler {
	mux := http.NewServeMux()
	var mu sync.Mutex
	polls := 0
	deleted := false

	mux.HandleFunc("POST /databases", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "managed_database": map[string]any{"id": "db-1", "status": "deploying"}})
	})
	mux.HandleFunc("GET /databases", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success":           true,
			"managed_databases": map[string]any{"current_page": 1, "last_page": 1, "data": []any{map[string]any{"id": "db-1", "name": "prod"}}},
		})
	})
	mux.HandleFunc("GET /database/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gone := deleted
		polls++
		status := "active"
		if polls < 2 {
			status = "deploying"
		}
		mu.Unlock()
		if gone {
			writeJSON(w, http.StatusNotFound, map[string]any{"message": "Database not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"success": true, "managed_database": map[string]any{"id": r.PathValue("id"), "status": status, "admin_user": "root"},
		})
	})
	mux.HandleFunc("DELETE /database/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		deleted = true
		mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "queued"})
	})
	mux.HandleFunc("POST /database/{id}/restart", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "restarting"})
	})
	mux.HandleFunc("POST /database/{id}/reset-password", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "ok", "password": "new-secret"})
	})
	mux.HandleFunc("POST /database/{id}/acknowledge-error", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "ack"})
	})

	// Parameter groups.
	mux.HandleFunc("POST /db/parameter-groups", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "parameter_group": map[string]any{"id": "pg-1", "name": "tuned"}})
	})
	mux.HandleFunc("GET /db/parameter-groups", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": true, "parameter_groups": []any{map[string]any{"id": "pg-1", "name": "tuned"}},
		})
	})
	mux.HandleFunc("DELETE /db/parameter-group/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "deleted"})
	})
	return mux
}

func TestManagedDatabase_CreateConvergesAndActions(t *testing.T) {
	cs := connectSession(t, managedDatabaseMock())

	res := callTool(t, cs, "user.managed_database.create", map[string]any{
		"name": "prod", "engine": "postgresql", "engine_version": "16", "db_plan_id": "dp-1",
		"vpc_id": "vpc-1", "vpc_subnet_id": "sub-1",
	})
	var created tools.ManagedDatabaseResult
	unmarshalResult(t, res, &created)
	if created.ManagedDatabase["id"] != "db-1" || created.ManagedDatabase["status"] != "active" {
		t.Fatalf("create = %v, want db-1/active", created.ManagedDatabase)
	}

	res = callTool(t, cs, "user.managed_database.reset_password", map[string]any{"id": "db-1"})
	var pw tools.PasswordResult
	unmarshalResult(t, res, &pw)
	if pw.Password != "new-secret" {
		t.Errorf("reset_password = %q, want new-secret", pw.Password)
	}

	res = callTool(t, cs, "user.managed_database.restart", map[string]any{"id": "db-1", "confirm": true})
	var ok tools.OKResult
	unmarshalResult(t, res, &ok)
	if !ok.OK {
		t.Errorf("restart ok = false")
	}
}

func TestManagedDatabase_DeleteConfirmConverges(t *testing.T) {
	cs := connectSession(t, managedDatabaseMock())
	res := callTool(t, cs, "user.managed_database.delete", map[string]any{"id": "db-1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "confirm") {
		t.Fatalf("delete without confirm should refuse; got %q", resultText(t, res))
	}
	res = callTool(t, cs, "user.managed_database.delete", map[string]any{"id": "db-1", "confirm": true})
	var del tools.DeleteResult
	unmarshalResult(t, res, &del)
	if !del.Deleted {
		t.Errorf("confirmed delete did not converge")
	}
}

func TestManagedDatabaseDelete_PublicIPInFlightRefusal(t *testing.T) {
	t.Setenv("IAAS_MCP_POLL_INTERVAL", "1ms")
	const dbMsg = "The database cannot be deleted right now because a change to its public address is still being applied. Try again in a couple of minutes."
	for _, tc := range []struct {
		name       string
		message    string
		retryAfter string
		requestID  string
		wantWait   string
	}{
		{
			name:       "database",
			message:    dbMsg,
			retryAfter: "120",
			requestID:  "req-db-ip-1",
			wantWait:   "2m0s",
		},
		{
			name:       "cache",
			message:    "The cache cannot be deleted right now because a change to its public address is still being applied. Try again in a couple of minutes.",
			retryAfter: "120",
			wantWait:   "2m0s",
		},
		{
			name:      "missing_retry_after",
			message:   dbMsg,
			requestID: "req-db-ip-2",
			wantWait:  "a short while",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes, shows atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("DELETE /database/{id}", func(w http.ResponseWriter, r *http.Request) {
				deletes.Add(1)
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				if tc.requestID != "" {
					w.Header().Set("X-Request-Id", tc.requestID)
				}
				writeJSON(w, http.StatusConflict, map[string]any{
					"success": false,
					"reason":  "public_ip_operation_in_flight",
					"message": tc.message,
				})
			})
			mux.HandleFunc("GET /database/{id}", func(w http.ResponseWriter, r *http.Request) {
				shows.Add(1)
				writeJSON(w, http.StatusOK, map[string]any{
					"success":          true,
					"managed_database": map[string]any{"id": r.PathValue("id"), "status": "active"},
				})
			})

			cs := connectProductionClientSession(t, mux)
			res := callTool(t, cs, "user.managed_database.delete", map[string]any{"id": "db-1", "confirm": true})
			if !res.IsError {
				t.Fatalf("expected error result for 409 public_ip_operation_in_flight, got success: %s", resultText(t, res))
			}
			msg := resultText(t, res)
			want := "refused (public_ip_operation_in_flight): a public address change is still being applied; nothing was changed, repeat the same call after " + tc.wantWait + ": 409: " + tc.message + " (reason: public_ip_operation_in_flight)"
			if tc.requestID != "" {
				want += " (request id: " + tc.requestID + ")"
			}
			if msg != want {
				t.Errorf("error = %q\nwant  = %q", msg, want)
			}
			if strings.Contains(msg, "for this instance") {
				t.Errorf("error should not refer to an instance: %q", msg)
			}
			if deletes.Load() != 1 || shows.Load() != 0 {
				t.Errorf("deletes=%d shows=%d; want exactly 1 DELETE and 0 GET polls", deletes.Load(), shows.Load())
			}
		})
	}
}

func TestManagedDatabaseDelete_DatabaseDeleteRefused(t *testing.T) {
	t.Setenv("IAAS_MCP_POLL_INTERVAL", "1ms")
	for _, tc := range []struct {
		name      string
		message   string
		requestID string
	}{
		{
			name:      "database",
			message:   "The database could not be deleted and has been kept. An operation on it may still be running: try again in a few minutes, and contact support if it keeps failing.",
			requestID: "req-db-del-1",
		},
		{
			name:    "cache",
			message: "The cache could not be deleted and has been kept. An operation on it may still be running: try again in a few minutes, and contact support if it keeps failing.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes, shows atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("DELETE /database/{id}", func(w http.ResponseWriter, r *http.Request) {
				deletes.Add(1)
				if tc.requestID != "" {
					w.Header().Set("X-Request-Id", tc.requestID)
				}
				writeJSON(w, http.StatusConflict, map[string]any{
					"success": false,
					"reason":  "database_delete_refused",
					"message": tc.message,
				})
			})
			mux.HandleFunc("GET /database/{id}", func(w http.ResponseWriter, r *http.Request) {
				shows.Add(1)
				writeJSON(w, http.StatusOK, map[string]any{
					"success":          true,
					"managed_database": map[string]any{"id": r.PathValue("id"), "status": "active"},
				})
			})

			cs := connectProductionClientSession(t, mux)
			res := callTool(t, cs, "user.managed_database.delete", map[string]any{"id": "db-1", "confirm": true})
			if !res.IsError {
				t.Fatalf("expected error result for 409 database_delete_refused, got success: %s", resultText(t, res))
			}
			msg := resultText(t, res)
			want := "409: " + tc.message + " (reason: database_delete_refused)"
			if tc.requestID != "" {
				want += " (request id: " + tc.requestID + ")"
			}
			if msg != want {
				t.Errorf("error = %q\nwant  = %q", msg, want)
			}
			if deletes.Load() != 1 || shows.Load() != 0 {
				t.Errorf("deletes=%d shows=%d; want exactly 1 DELETE and 0 GET polls", deletes.Load(), shows.Load())
			}
		})
	}
}

func TestDBParameterGroup_CRUD(t *testing.T) {
	cs := connectSession(t, managedDatabaseMock())

	res := callTool(t, cs, "user.db_parameter_group.create", map[string]any{
		"name": "tuned", "engine": "mysql", "parameters": map[string]any{"max_connections": "200"},
	})
	var created tools.DBParameterGroupResult
	unmarshalResult(t, res, &created)
	if created.ParameterGroup["id"] != "pg-1" {
		t.Fatalf("create id = %v, want pg-1", created.ParameterGroup["id"])
	}

	res = callTool(t, cs, "user.db_parameter_group.list", map[string]any{})
	var list tools.DBParameterGroupListResult
	unmarshalResult(t, res, &list)
	if list.Count != 1 {
		t.Errorf("list count = %d, want 1", list.Count)
	}

	res = callTool(t, cs, "user.db_parameter_group.delete", map[string]any{"id": "pg-1", "confirm": true})
	var del tools.DeleteResult
	unmarshalResult(t, res, &del)
	if !del.Deleted {
		t.Errorf("delete did not succeed")
	}
}
