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
		writeJSON(w, 200, map[string]any{"success": true, "task_id": "task-99", "message": "started"})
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

	// Upgrade returns task_id and explains how to check status.
	res = callTool(t, cs, "user.managed_database.upgrade", map[string]any{"id": "db-1", "target_version": "8.4"})
	var upg tools.UpgradeManagedDatabaseResult
	unmarshalResult(t, res, &upg)
	if !upg.OK || upg.TaskID != "task-99" || !strings.Contains(upg.Message, "user.managed_database.get") {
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

func TestMapError_355Refusals(t *testing.T) {
	for _, tc := range []struct {
		reason, want string
	}{
		{"restart_confirmation_required", "cuts active connections"},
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
