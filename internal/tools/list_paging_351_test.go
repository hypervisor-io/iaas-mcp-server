package tools_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

// MCP-PAGING-351: the admin api/v1 envelope is {success, data:[...], meta:{current_page,
// per_page, total, last_page}} (App\Http\Middleware\ApiEnvelope). The list tools
// returned page 1 only (admin image list: 10 of 26). These tests drive the real tool
// path against a fake that answers in that exact shape.

func envelopePage(total, per int, r *http.Request, row func(i int) map[string]any) map[string]any {
	page := 1
	if v := r.URL.Query().Get("page"); v != "" {
		page, _ = strconv.Atoi(v)
	}
	last := (total + per - 1) / per
	rows := []any{}
	for i := (page-1)*per + 1; i <= page*per && i <= total; i++ {
		rows = append(rows, row(i))
	}
	return map[string]any{
		"success": true,
		"data":    rows,
		"meta":    map[string]any{"current_page": page, "per_page": per, "total": total, "last_page": last},
	}
}

func pagedAdminMock(total int, hits *int32) http.Handler {
	mux := http.NewServeMux()
	for _, p := range []string{"/v1/images", "/v1/tasks", "/v1/system/admin-logs"} {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(hits, 1)
			writeJSON(w, http.StatusOK, envelopePage(total, 10, r, func(i int) map[string]any {
				return map[string]any{"id": fmt.Sprintf("row-%d", i)}
			}))
		})
	}
	return mux
}

func TestAdminListTools_ReturnEveryPageOfTheAdminEnvelope(t *testing.T) {
	var hits int32
	cs := connectSession(t, pagedAdminMock(36, &hits))
	for _, name := range []string{"admin.image.list", "admin.task.list", "admin.system.admin_logs"} {
		hits = 0
		res := callTool(t, cs, name, map[string]any{})
		var list tools.AdminListResult
		unmarshalResult(t, res, &list)
		if list.Count != 36 || len(list.Items) != 36 {
			t.Errorf("%s count=%d items=%d, want 36 (page-1-only regression)", name, list.Count, len(list.Items))
		}
		if list.Truncated {
			t.Errorf("%s truncated=true with 36 rows under the 1000 cap", name)
		}
		if hits != 4 {
			t.Errorf("%s requests = %d, want 4", name, hits)
		}
	}
}

func TestAdminListTools_LimitCapsAndMarksTruncated(t *testing.T) {
	var hits int32
	cs := connectSession(t, pagedAdminMock(36, &hits))
	res := callTool(t, cs, "admin.image.list", map[string]any{"limit": 15})
	var list tools.AdminListResult
	unmarshalResult(t, res, &list)
	if list.Count != 15 || !list.Truncated {
		t.Fatalf("count=%d truncated=%v, want 15 and true", list.Count, list.Truncated)
	}
	if hits != 2 {
		t.Errorf("requests = %d, want 2 (stops once the cap is reached)", hits)
	}
}

func TestAdminListTools_LimitAboveMaxIsClamped(t *testing.T) {
	var hits int32
	cs := connectSession(t, pagedAdminMock(36, &hits))
	res := callTool(t, cs, "admin.image.list", map[string]any{"limit": 999999})
	var list tools.AdminListResult
	unmarshalResult(t, res, &list)
	if list.Count != 36 || list.Truncated {
		t.Fatalf("count=%d truncated=%v, want all 36 and not truncated", list.Count, list.Truncated)
	}
}

func TestUserListTools_NamedPaginatorReturnsEveryPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /load-balancers", func(w http.ResponseWriter, r *http.Request) {
		env := envelopePage(23, 10, r, func(i int) map[string]any { return map[string]any{"id": fmt.Sprintf("lb-%d", i)} })
		pag := map[string]any{"data": env["data"], "current_page": env["meta"].(map[string]any)["current_page"], "last_page": env["meta"].(map[string]any)["last_page"]}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "load_balancers": pag})
	})
	cs := connectSession(t, mux)
	res := callTool(t, cs, "user.load_balancer.list", map[string]any{})
	var list tools.ItemsResult
	unmarshalResult(t, res, &list)
	if list.Count != 23 {
		t.Fatalf("count=%d, want 23 (page-1-only regression)", list.Count)
	}
}

// Every tool whose result is a list must take a limit and say truncated. Tools whose array is a part of one object
// (get, create, update, ...) or a small fixed set are not lists.
func TestListToolSchemasExposeLimitAndTruncated(t *testing.T) {
	notLists := regexp.MustCompile(`\.(get|create|update|restart|replace|bulk_add|set_env|attach_instance|delete)$|guest_ips|presets|event_kinds|providers|terminal_sessions`)
	cs := connectSession(t, http.NewServeMux())
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, tl := range res.Tools {
		out, _ := tl.OutputSchema.(map[string]any)
		props, _ := out["properties"].(map[string]any)
		hasArray := false
		for _, v := range props {
			m, ok := v.(map[string]any)
			if !ok {
				continue
			}
			if m["type"] == "array" {
				hasArray = true
			}
			if ts, ok := m["type"].([]any); ok {
				for _, x := range ts {
					if x == "array" {
						hasArray = true
					}
				}
			}
		}
		if !hasArray || notLists.MatchString(tl.Name) {
			continue
		}
		checked++
		in, _ := tl.InputSchema.(map[string]any)["properties"].(map[string]any)
		if _, ok := in["limit"]; !ok {
			t.Errorf("%s returns a list but takes no limit", tl.Name)
		}
		if _, ok := props["truncated"]; !ok {
			t.Errorf("%s returns a list but its result has no truncated", tl.Name)
		}
	}
	if checked < 100 {
		t.Errorf("only %d list tools found; the check is not looking at the tool set", checked)
	}
}

func userInstanceMock(total int, hits *int32, perPages *[]string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /instances", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		*perPages = append(*perPages, r.URL.Query().Get("per_page"))
		per := 100
		page := 1
		if v := r.URL.Query().Get("page"); v != "" {
			page, _ = strconv.Atoi(v)
		}
		rows := []any{}
		for i := (page-1)*per + 1; i <= page*per && i <= total; i++ {
			rows = append(rows, map[string]any{"id": fmt.Sprintf("i-%d", i)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"current_page": page, "last_page": (total + per - 1) / per, "total": total, "data": rows})
	})
	return mux
}

func TestUserListTool_CapTruncatesAndAsksForBigPages(t *testing.T) {
	var hits int32
	var perPages []string
	cs := connectSession(t, userInstanceMock(1500, &hits, &perPages))
	res := callTool(t, cs, "user.instance.list", map[string]any{})
	var list tools.InstanceListResult
	unmarshalResult(t, res, &list)
	if list.Count != 1000 || len(list.Instances) != 1000 || !list.Truncated {
		t.Fatalf("count=%d rows=%d truncated=%v, want 1000 rows and truncated", list.Count, len(list.Instances), list.Truncated)
	}
	for _, p := range perPages {
		if p != "100" {
			t.Errorf("per_page = %q, want 100", p)
		}
	}
}

func TestUserListTool_ExactFitIsNotTruncated(t *testing.T) {
	var hits int32
	var perPages []string
	cs := connectSession(t, userInstanceMock(30, &hits, &perPages))
	res := callTool(t, cs, "user.instance.list", map[string]any{"limit": 30})
	var list tools.InstanceListResult
	unmarshalResult(t, res, &list)
	if list.Count != 30 || list.Truncated {
		t.Fatalf("count=%d truncated=%v, want 30 and not truncated", list.Count, list.Truncated)
	}
	res = callTool(t, cs, "user.instance.list", map[string]any{"limit": 29})
	list = tools.InstanceListResult{}
	unmarshalResult(t, res, &list)
	if list.Count != 29 || !list.Truncated {
		t.Fatalf("count=%d truncated=%v, want 29 and truncated", list.Count, list.Truncated)
	}
}

func TestLogLikeListsDefaultToOneHundred(t *testing.T) {
	var hits int32
	cs := connectSession(t, pagedAdminMock(400, &hits))
	res := callTool(t, cs, "admin.task.list", map[string]any{})
	var list tools.AdminListResult
	unmarshalResult(t, res, &list)
	if list.Count != 100 || !list.Truncated {
		t.Fatalf("admin.task.list count=%d truncated=%v, want 100 and truncated", list.Count, list.Truncated)
	}
	res = callTool(t, cs, "admin.image.list", map[string]any{})
	list = tools.AdminListResult{}
	unmarshalResult(t, res, &list)
	if list.Count != 400 || list.Truncated {
		t.Fatalf("admin.image.list count=%d truncated=%v, want all 400 under the 1000 default", list.Count, list.Truncated)
	}
	res = callTool(t, cs, "admin.task.list", map[string]any{"limit": 250})
	list = tools.AdminListResult{}
	unmarshalResult(t, res, &list)
	if list.Count != 250 {
		t.Fatalf("admin.task.list limit 250 count=%d", list.Count)
	}
}

func TestAdminImageList_PassesFiltersAndPages(t *testing.T) {
	var queries []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/images", func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		writeJSON(w, http.StatusOK, envelopePage(14, 10, r, func(i int) map[string]any { return map[string]any{"id": fmt.Sprintf("img-%d", i)} }))
	})
	cs := connectSession(t, mux)
	res := callTool(t, cs, "admin.image.list", map[string]any{"scope": "all", "enabled": "all", "search": "ubuntu", "purpose": "user"})
	var list tools.AdminListResult
	unmarshalResult(t, res, &list)
	if list.Count != 14 {
		t.Fatalf("count = %d, want 14", list.Count)
	}
	if len(queries) != 2 {
		t.Fatalf("requests = %v", queries)
	}
	for _, want := range []string{"scope=all", "enabled=all", "search=ubuntu", "purpose=user"} {
		if !strings.Contains(queries[0], want) || !strings.Contains(queries[1], want) {
			t.Errorf("query %v lacks %s", queries, want)
		}
	}
}
