package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

type cacheAPI struct {
	mu         sync.Mutex
	createBody map[string]any
	taskStatus string // "failed" takes the resize back
	old        bool   // an older panel: no resize_pending
	left       int    // reads that still show the resize as pending
	reads      int
	resized    bool
}

func (a *cacheAPI) handler() http.Handler {
	mux := http.NewServeMux()
	on := func(pattern string, h func(r *http.Request) any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			a.mu.Lock()
			defer a.mu.Unlock()
			writeJSON(w, http.StatusOK, h(r))
		})
	}
	row := func() map[string]any {
		plan, pending := "plan-1", false
		if a.resized {
			a.reads++
			plan, pending = "plan-2", a.left > 0
			if pending {
				a.left--
			} else if a.taskStatus == "failed" {
				plan = "plan-1"
			}
		}
		db := map[string]any{"id": "db-1", "instance_id": "vm-1", "engine": "valkey", "status": "active", "port": 6379,
			"tls_mode": "required", "persistence_mode": "none", "cache_topology": "standalone", "db_plan_id": plan,
			"instance": map[string]any{"pending_restart": a.resized}}
		if !a.old {
			db["resize_pending"] = pending
		}
		return db
	}
	on("POST /databases", func(r *http.Request) any {
		a.createBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&a.createBody)
		return map[string]any{"success": true, "managed_database": map[string]any{"id": "db-1", "status": "deploying"}}
	})
	on("GET /databases", func(*http.Request) any {
		return map[string]any{"success": true, "managed_databases": map[string]any{"current_page": 1, "last_page": 1, "data": []any{row()}}}
	})
	on("GET /database/{id}", func(*http.Request) any {
		return map[string]any{"success": true, "managed_database": row()}
	})
	on("PATCH /database/{id}/resize", func(*http.Request) any {
		a.resized = true
		return map[string]any{"success": true, "restart_required": true, "message": "Resize started."}
	})
	on("GET /tasks", func(*http.Request) any {
		data := []any{}
		if a.resized {
			data = append(data, map[string]any{"id": "t-1", "name": "Resizing managed database", "message": "The server refused the new size."})
		}
		return map[string]any{"data": data}
	})
	on("POST /database/{id}/restart", func(*http.Request) any {
		return map[string]any{"success": true, "message": "The server is restarting to apply the new size."}
	})
	return mux
}

func TestManagedCache_CreateFieldsResizeAndRestart(t *testing.T) {
	t.Setenv("IAAS_MCP_POLL_INTERVAL", "1ms")
	api := &cacheAPI{left: 3}
	cs := connectSession(t, api.handler())

	var created tools.ManagedDatabaseResult
	unmarshalResult(t, callTool(t, cs, "user.managed_database.create", map[string]any{
		"name": "c1", "engine": "valkey", "engine_version": "8.1", "db_plan_id": "plan-1", "vpc_id": "vpc-1", "vpc_subnet_id": "sub-1",
		"cache_topology": "standalone", "persistence_mode": "none", "tls_mode": "required",
	}), &created)
	for key, want := range map[string]string{"cache_topology": "standalone", "persistence_mode": "none", "tls_mode": "required"} {
		if api.createBody[key] != want {
			t.Errorf("create body %s = %v, want %s", key, api.createBody[key], want)
		}
	}
	if created.ManagedDatabase["connection_port"] != float64(6380) {
		t.Errorf("connection_port = %v", created.ManagedDatabase["connection_port"])
	}

	var list tools.ManagedDatabaseListResult
	unmarshalResult(t, callTool(t, cs, "user.managed_database.list", map[string]any{}), &list)
	if len(list.Databases) != 1 || list.Databases[0]["connection_port"] != float64(6380) {
		t.Errorf("list = %v", list.Databases)
	}

	var resized tools.ResizeManagedDatabaseResult
	unmarshalResult(t, callTool(t, cs, "user.managed_database.resize", map[string]any{"id": "db-1", "db_plan_id": "plan-2"}), &resized)
	if !resized.RestartRequired || resized.ManagedDatabase["db_plan_id"] != "plan-2" {
		t.Errorf("resize = %+v", resized)
	}
	if resized.Message != "Resize started." {
		t.Errorf("resize message = %q, want %q", resized.Message, "Resize started.")
	}

	var ok tools.OKResult
	unmarshalResult(t, callTool(t, cs, "user.managed_database.restart", map[string]any{"id": "db-1", "confirm": true}), &ok)
	if ok.Message != "The server is restarting to apply the new size." {
		t.Errorf("restart message = %q", ok.Message)
	}
}

func TestManagedCache_FailedResizeIsAnError(t *testing.T) {
	t.Setenv("IAAS_MCP_POLL_INTERVAL", "1ms")
	cs := connectSession(t, (&cacheAPI{taskStatus: "failed", left: 3}).handler())
	res := callTool(t, cs, "user.managed_database.resize", map[string]any{"id": "db-1", "db_plan_id": "plan-2"})
	body, _ := json.Marshal(res.Content)
	if !res.IsError || !strings.Contains(string(body), "previous plan and price are back") || !strings.Contains(string(body), "The server refused the new size.") {
		t.Fatalf("result = %s", body)
	}
}

func TestManagedCache_ResizeOnAnOlderPanel(t *testing.T) {
	t.Setenv("IAAS_MCP_POLL_INTERVAL", "1ms")
	api := &cacheAPI{old: true}
	cs := connectSession(t, api.handler())
	var resized tools.ResizeManagedDatabaseResult
	unmarshalResult(t, callTool(t, cs, "user.managed_database.resize", map[string]any{"id": "db-1", "db_plan_id": "plan-2"}), &resized)
	if resized.ManagedDatabase["db_plan_id"] != "plan-2" || api.reads < 12 {
		t.Fatalf("resize = %+v, reads = %d", resized, api.reads)
	}
	if !strings.Contains(resized.Message, "Resize started. This panel does not report whether a resize finished.") || !strings.Contains(resized.Message, "user.task.list") {
		t.Errorf("older-panel resize message = %q", resized.Message)
	}
	listed, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range listed.Tools {
		if tl.Name == "user.managed_database.resize" {
			if !strings.Contains(tl.Description, "A panel that sends no resize_pending does not report the outcome") {
				t.Errorf("resize description lacks older-panel note: %q", tl.Description)
			}
			return
		}
	}
	t.Fatal("user.managed_database.resize not found in ListTools")
}

func TestMapError_ManagedDatabaseRefusals(t *testing.T) {
	for _, tc := range []struct {
		status       int
		reason, want string
	}{
		{409, "task_running", "retryable"},
		{409, "resize_pending", "retryable"},
		{409, "restart_pending", "for a restart call do not repeat"},
		{409, "restart_pending", "for other calls repeat in a few minutes"},
		{409, "database_busy", "another operation is running"},
		{409, "database_suspended", "suspended"},
		{409, "insufficient_host_memory", "smaller plan"},
		{409, "restart_refused", "may still switch off"},
		{409, "restart_refused", "check the database before repeating"},
		{409, "start_refused", "tried again automatically"},
		{409, "start_refused", "last_error"},
		{409, "plan_in_use", "was not deleted"},
		{409, "node_upgrade_required", "contact support"},
		{422, "cache_not_supported_on_location", "another location"},
		{422, "cache_topology_not_supported", "standalone"},
		{422, "replica_needs_persistence", "without persistence"},
		{422, "replica_tls_not_supported", "requires TLS"},
	} {
		apiErr := &client.APIError{Status: tc.status, Reason: tc.reason, Message: "panel text"}
		got := tools.MapError(apiErr)
		if !strings.Contains(got.Error(), tc.want) || !strings.Contains(got.Error(), tc.reason) || !errors.Is(got, apiErr) {
			t.Errorf("%s: %v", tc.reason, got)
		}
	}
}

func TestManagedDatabaseToolDescriptions_CreateAndRestart(t *testing.T) {
	cs := connectSession(t, (&cacheAPI{}).handler())
	listed, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, tl := range listed.Tools {
		switch tl.Name {
		case "user.managed_database.create":
			seen++
			if strings.Contains(tl.Description, "cache_topology_not_supported") {
				t.Errorf("create description still names cache_topology_not_supported: %q", tl.Description)
			}
			if !strings.Contains(tl.Description, "422 validation error on the field cache_topology") {
				t.Errorf("create description lacks cache_topology validation note: %q", tl.Description)
			}
		case "user.managed_database.restart":
			seen++
			if strings.Contains(tl.Description, "nothing is stopped by a refusal") {
				t.Errorf("restart description still lumps all refusals under nothing is stopped: %q", tl.Description)
			}
			for _, want := range []string{
				"409 task_running, database_busy, resize_pending, database_suspended or insufficient_host_memory: nothing is stopped.",
				"409 restart_pending: the database is already being restarted and this request sends nothing more.",
				"409 restart_refused: the restart was not confirmed and the server may still switch off (if it does, it is started again automatically); check the database before repeating.",
				"409 start_refused: the server was off and could not be started yet; the start is tried again automatically for a while, and if the server stays off last_error says so and restart starts it.",
			} {
				if !strings.Contains(tl.Description, want) {
					t.Errorf("restart description lacks %q:\n%q", want, tl.Description)
				}
			}
		}
	}
	if seen != 2 {
		t.Fatalf("saw %d tools, want 2", seen)
	}
}
