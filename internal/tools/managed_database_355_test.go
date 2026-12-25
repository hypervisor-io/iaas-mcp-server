package tools_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

func TestManagedDatabase355_ParameterRestartConfirmAndAsyncUpgrade(t *testing.T) {
	mux := http.NewServeMux()
	var lastPG, lastAttach, lastDetach, lastRetry map[string]any

	mux.HandleFunc("PATCH /database/{id}/parameter-group", func(w http.ResponseWriter, r *http.Request) {
		lastPG = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastPG)
		if _, ok := lastPG["restart"]; !ok {
			writeJSON(w, 409, map[string]any{"success": false, "reason": "restart_confirmation_required", "message": "needs restart"})
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "restart_pending": lastPG["restart"] == "later", "message": "ok"})
	})
	mux.HandleFunc("POST /database/{id}/upgrade", func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["parameter_group_id"] != nil {
			writeJSON(w, 200, map[string]any{"success": true, "task_id": "task-99", "message": "Panel upgrade message with offline notice (pg=" + body["parameter_group_id"].(string) + ")."})
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "task_id": "task-99", "message": "Panel upgrade message: database is offline while upgrading."})
	})
	mux.HandleFunc("POST /networking/db-backup-policy/{id}/attach", func(w http.ResponseWriter, r *http.Request) {
		lastAttach = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastAttach)
		writeJSON(w, 200, map[string]any{"success": true, "message": "ok"})
	})
	mux.HandleFunc("POST /networking/db-backup-policy/{id}/detach", func(w http.ResponseWriter, r *http.Request) {
		lastDetach = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastDetach)
		writeJSON(w, 200, map[string]any{"success": true, "message": "ok"})
	})
	mux.HandleFunc("POST /database/{id}/retry-pitr", func(w http.ResponseWriter, r *http.Request) {
		lastRetry = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&lastRetry)
		if lastRetry["confirm_restart"] != true {
			writeJSON(w, 409, map[string]any{"success": false, "reason": "restart_confirmation_required", "message": "confirm restart"})
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "message": "ok"})
	})

	cs := connectSession(t, mux)

	// Missing restart surfaces restart_confirmation_required guidance.
	res := callTool(t, cs, "user.managed_database.apply_parameter_group", map[string]any{"id": "db-1", "parameter_group_id": "pg-1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "restart_confirmation_required") {
		t.Fatalf("expected restart_confirmation_required, got %s", resultText(t, res))
	}
	if _, ok := lastPG["restart"]; ok {
		t.Fatalf("expected omitted restart, got %v", lastPG)
	}

	// restart="later" returns restart_pending: true.
	res = callTool(t, cs, "user.managed_database.apply_parameter_group", map[string]any{"id": "db-1", "parameter_group_id": "pg-1", "restart": "later"})
	var pgOut tools.DBApplyParameterGroupResult
	unmarshalResult(t, res, &pgOut)
	if !pgOut.OK || !pgOut.RestartPending || lastPG["restart"] != "later" {
		t.Fatalf("apply later = %+v body=%v", pgOut, lastPG)
	}

	// Invalid restart value refused locally.
	res = callTool(t, cs, "user.managed_database.apply_parameter_group", map[string]any{"id": "db-1", "parameter_group_id": "pg-1", "restart": "never"})
	if !res.IsError {
		t.Fatalf("expected error for invalid restart value")
	}

	// Upgrade without confirm is refused before calling the API.
	res = callTool(t, cs, "user.managed_database.upgrade", map[string]any{"id": "db-1", "target_version": "8.4"})
	if !res.IsError || !strings.Contains(resultText(t, res), "OFFLINE") || !strings.Contains(resultText(t, res), "Ask the user first") {
		t.Fatalf("expected upgrade confirm refusal, got %s", resultText(t, res))
	}

	// Upgrade with confirm returns the panel's message, task_id, and passes optional parameter_group_id.
	res = callTool(t, cs, "user.managed_database.upgrade", map[string]any{"id": "db-1", "target_version": "8.4", "parameter_group_id": "pg-84", "confirm": true})
	var upg tools.UpgradeManagedDatabaseResult
	unmarshalResult(t, res, &upg)
	if !upg.OK || upg.TaskID != "task-99" || !strings.Contains(upg.Message, "Panel upgrade message") || !strings.Contains(upg.Message, "pg-84") || !strings.Contains(upg.Message, "user.managed_database.get") {
		t.Fatalf("upgrade = %+v", upg)
	}

	// Backup policy attach/detach and retry-pitr pass confirm_restart.
	callTool(t, cs, "user.db_backup_policy.attach_database", map[string]any{"policy_id": "p-1", "database_id": "db-1", "confirm_restart": true})
	if lastAttach["confirm_restart"] != true {
		t.Fatalf("attach confirm_restart = %v", lastAttach)
	}
	callTool(t, cs, "user.db_backup_policy.detach_database", map[string]any{"policy_id": "p-1", "database_id": "db-1", "confirm_restart": true})
	if lastDetach["confirm_restart"] != true {
		t.Fatalf("detach confirm_restart = %v", lastDetach)
	}
	res = callTool(t, cs, "user.managed_database.retry_pitr", map[string]any{"id": "db-1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "restart_confirmation_required") {
		t.Fatalf("expected restart_confirmation_required for retry_pitr, got %s", resultText(t, res))
	}
	res = callTool(t, cs, "user.managed_database.retry_pitr", map[string]any{"id": "db-1", "confirm_restart": true})
	var ok tools.OKResult
	unmarshalResult(t, res, &ok)
	if !ok.OK || lastRetry["confirm_restart"] != true {
		t.Fatalf("retry_pitr = %+v body=%v", ok, lastRetry)
	}
}

func TestManagedDatabase355_ConfirmGatesAndUserFirst(t *testing.T) {
	calls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, 200, map[string]any{"success": true, "message": "ok"})
	})
	cs := connectSession(t, mux)

	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"user.managed_database.upgrade", map[string]any{"id": "db-1", "target_version": "8.4"}, "OFFLINE"},
		{"user.managed_database.retry", map[string]any{"id": "db-1", "confirm_data_loss": true}, "rebuilds the server, all data on it is deleted"},
		{"user.managed_database.restore", map[string]any{"id": "db-1", "backup_id": "b-1"}, "OVERWRITES"},
		{"user.managed_database.restore_pitr", map[string]any{"id": "db-1", "target_time": "2026-12-01T00:00:00Z"}, "OVERWRITES"},
		{"user.managed_database.restart", map[string]any{"id": "db-1"}, "active connections"},
		{"user.managed_database.apply_parameter_group", map[string]any{"id": "db-1", "parameter_group_id": "pg-1", "restart": "now"}, "active connections"},
		{"user.managed_database.delete", map[string]any{"id": "db-1"}, "no way back"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			res := callTool(t, cs, tc.tool, tc.args)
			msg := resultText(t, res)
			if !res.IsError || !strings.Contains(msg, tc.want) || !strings.Contains(msg, "Ask the user first") {
				t.Fatalf("%s refusal = %q, want %q and 'Ask the user first'", tc.tool, msg, tc.want)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("expected 0 HTTP calls on unconfirmed destructive actions, got %d", calls)
	}
}

func TestManagedDatabase355_ApplyParameterGroupPlatformSettings(t *testing.T) {
	var rawBodies []map[string]json.RawMessage
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /database/{id}/parameter-group", func(w http.ResponseWriter, r *http.Request) {
		raw := map[string]json.RawMessage{}
		_ = json.NewDecoder(r.Body).Decode(&raw)
		rawBodies = append(rawBodies, raw)
		writeJSON(w, 200, map[string]any{"success": true, "message": "returned to platform settings"})
	})
	cs := connectSession(t, mux)

	// Null parameter_group_id sends literal JSON null.
	res := callTool(t, cs, "user.managed_database.apply_parameter_group", map[string]any{"id": "db-1", "parameter_group_id": nil, "restart": "later"})
	if res.IsError {
		t.Fatalf("null parameter_group_id failed: %s", resultText(t, res))
	}
	if string(rawBodies[0]["parameter_group_id"]) != "null" {
		t.Fatalf("expected literal JSON null, got %s", string(rawBodies[0]["parameter_group_id"]))
	}

	// platform_settings: true also sends literal JSON null.
	res = callTool(t, cs, "user.managed_database.apply_parameter_group", map[string]any{"id": "db-1", "platform_settings": true, "restart": "now", "confirm": true})
	if res.IsError {
		t.Fatalf("platform_settings failed: %s", resultText(t, res))
	}
	if string(rawBodies[1]["parameter_group_id"]) != "null" {
		t.Fatalf("expected literal JSON null, got %s", string(rawBodies[1]["parameter_group_id"]))
	}

	// Empty string, conflict, and missing are rejected cleanly before HTTP call.
	for _, args := range []map[string]any{
		{"id": "db-1", "parameter_group_id": ""},
		{"id": "db-1", "parameter_group_id": "pg-1", "platform_settings": true},
		{"id": "db-1"},
	} {
		if r := callTool(t, cs, "user.managed_database.apply_parameter_group", args); !r.IsError {
			t.Fatalf("expected error for args %v", args)
		}
	}
	if len(rawBodies) != 2 {
		t.Fatalf("expected only 2 HTTP calls, got %d", len(rawBodies))
	}
}

func TestManagedDatabase355_RetryConfirmDataLossPassthrough(t *testing.T) {
	var seen []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /database/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, body)
		if body["confirm_data_loss"] != true {
			writeJSON(w, 409, map[string]any{"success": false, "reason": "data_loss_confirmation_required", "message": "confirm_data_loss must be true"})
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "message": "retry queued"})
	})
	cs := connectSession(t, mux)

	// confirm_data_loss=false must be forwarded unchanged, never auto-filled to true.
	res := callTool(t, cs, "user.managed_database.retry", map[string]any{"id": "db-1", "confirm": true, "confirm_data_loss": false})
	if !res.IsError || !strings.Contains(resultText(t, res), "data_loss_confirmation_required") {
		t.Fatalf("expected data_loss_confirmation_required, got %s", resultText(t, res))
	}
	if len(seen) != 1 || seen[0]["confirm_data_loss"] != false {
		t.Fatalf("expected confirm_data_loss=false passed unchanged, got %v", seen)
	}

	// confirm_data_loss=true succeeds and forwards true.
	res = callTool(t, cs, "user.managed_database.retry", map[string]any{"id": "db-1", "confirm": true, "confirm_data_loss": true})
	var ok tools.OKResult
	unmarshalResult(t, res, &ok)
	if !ok.OK || len(seen) != 2 || seen[1]["confirm_data_loss"] != true {
		t.Fatalf("retry with confirm_data_loss=true = %+v seen=%v", ok, seen)
	}
}

// The panel answers upgrade_in_progress for an upgrade that is running and for
// one that could not be settled, where waiting never ends.
func TestMapError_stuckUpgradeSaysContactSupport(t *testing.T) {
	apiErr := &client.APIError{Status: 409, Reason: "upgrade_in_progress",
		Message: "An upgrade of this database did not finish. Contact support before changing it."}
	got := tools.MapError(apiErr)
	for _, want := range []string{"wait until it finishes", "did not finish", "status is error", "stop and tell the user to contact support"} {
		if hint := strings.TrimSuffix(got.Error(), apiErr.Error()); !strings.Contains(hint, want) {
			t.Errorf("hint = %q, want substring %q", hint, want)
		}
	}
}

func TestMapError_355Refusals(t *testing.T) {
	for _, tc := range []struct {
		reason, want string
	}{
		{"restart_confirmation_required", "Ask the user first"},
		{"restart_confirmation_required", "Prefer restart=\"later\""},
		{"upgrade_in_progress", "already open"},
		{"policy_in_use", "point-in-time recovery"},
		{"parameter_group_in_use", "still use this parameter group"},
		{"node_upgrade_required", "contact support"},
	} {
		apiErr := &client.APIError{Status: 409, Reason: tc.reason, Message: "panel text"}
		got := tools.MapError(apiErr)
		if !strings.Contains(got.Error(), tc.want) || !errors.Is(got, apiErr) {
			t.Errorf("%s: got %v, want substring %q", tc.reason, got, tc.want)
		}
	}
}
