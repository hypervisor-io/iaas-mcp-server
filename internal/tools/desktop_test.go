package tools_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Virtual Desktop tools (Beta, task 356): one tool per desktop endpoint, the
// create-time security_group_ids and desktop fields, the confirm gates, the
// one-time passwords and the asynchronous convergence.

// desktopMux wires the per-server desktop endpoints of instance "i1" onto a
// ServeMux with a shared stateful desktop, in the style of the firmware tests.
type desktopState struct {
	exists    atomic.Bool
	state     atomic.Value
	busy      atomic.Bool
	notice    atomic.Value
	needsRst  atomic.Bool
	clipboard atomic.Value

	mu        sync.Mutex
	enables   []map[string]any
	retries   []map[string]any
	settings  []map[string]any
	setusers  []map[string]any
	sessions  int
	deletes   int
	passwords int
}

func newDesktopState() *desktopState {
	s := &desktopState{}
	s.state.Store("ready")
	s.notice.Store("")
	s.clipboard.Store("off")
	return s
}

func (s *desktopState) envelope() map[string]any {
	notice := s.notice.Load().(string)
	var noticeVal any
	if notice != "" {
		noticeVal = notice
	}
	env := map[string]any{
		"success": true, "company_code": "abcde-fghij", "available": true,
		"can_manage": true, "account_left": nil, "users": []any{}, "desktop": nil,
	}
	if s.exists.Load() {
		env["desktop"] = map[string]any{
			"state": s.state.Load().(string), "reachable": true, "notice": noticeVal,
			"busy": s.busy.Load(), "mode": "managed", "windows_username": nil,
			"windows_domain": "", "admin": false, "clipboard": s.clipboard.Load().(string),
			"needs_reset": s.needsRst.Load(),
			"user":        map[string]any{"id": "u1", "username": "anna", "display_name": "Anna", "totp": false, "can_edit": true},
			"session":     nil, "firewall": nil,
		}
	}
	return env
}

func (s *desktopState) record(list *[]map[string]any, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	*list = append(*list, body)
	s.mu.Unlock()
}

func desktopMux(st *desktopState) *http.ServeMux {
	mux := http.NewServeMux()
	base := "/instance/i1/desktop"

	mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		if st.busy.Load() {
			st.busy.Store(false)
			st.state.Store("ready")
		}
		writeJSON(w, 200, st.envelope())
	})
	mux.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) {
		st.record(&st.enables, r)
		st.exists.Store(true)
		st.state.Store("ready")
		writeJSON(w, 200, map[string]any{"success": true, "password": "enable-one-time-pw"})
	})
	mux.HandleFunc("PUT "+base, func(w http.ResponseWriter, r *http.Request) {
		st.record(&st.settings, r)
		st.mu.Lock()
		if len(st.settings) > 0 {
			if cb, ok := st.settings[len(st.settings)-1]["clipboard"].(string); ok {
				st.clipboard.Store(cb)
			}
		}
		st.mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE "+base, func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.deletes++
		st.mu.Unlock()
		st.exists.Store(false)
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST "+base+"/retry", func(w http.ResponseWriter, r *http.Request) {
		st.record(&st.retries, r)
		if st.needsRst.Load() {
			st.needsRst.Store(false)
		}
		st.busy.Store(true) // the next GET flips it to ready (one poll)
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE "+base+"/session", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.sessions++
		st.mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST "+base+"/password", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.passwords++
		st.mu.Unlock()
		writeJSON(w, 200, map[string]any{"success": true, "password": "rotate-one-time-pw"})
	})
	mux.HandleFunc("PUT "+base+"/user", func(w http.ResponseWriter, r *http.Request) {
		st.record(&st.setusers, r)
		st.mu.Lock()
		last := st.setusers[len(st.setusers)-1]
		st.mu.Unlock()
		resp := map[string]any{"success": true}
		if last["user"] == "new" {
			resp["password"] = "setuser-one-time-pw"
		}
		writeJSON(w, 200, resp)
	})
	return mux
}

// TestDesktopEnable_PasswordOnceAndConverged: enable returns the one-time
// password exactly once in the result and waits for the setup (the desktop in
// the result is the converged one).
func TestDesktopEnable_PasswordOnceAndConverged(t *testing.T) {
	st := newDesktopState()
	st.busy.Store(true) // the first GET answers preparing/busy, then ready
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.enable", map[string]any{
		"id": "i1", "mode": "managed", "user": "new", "username": "anna", "display_name": "Anna",
	})
	var out struct {
		Desktop  map[string]any `json:"desktop"`
		Password string         `json:"password"`
		Warning  string         `json:"warning"`
	}
	unmarshalResult(t, res, &out)
	if out.Password != "enable-one-time-pw" {
		t.Errorf("password = %q; want the one-time password", out.Password)
	}
	if out.Desktop["state"] != "ready" {
		t.Errorf("desktop state = %v; want ready (converged)", out.Desktop["state"])
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.enables) != 1 || st.enables[0]["mode"] != "managed" || st.enables[0]["user"] != "new" || st.enables[0]["username"] != "anna" {
		t.Errorf("enable body = %v", st.enables)
	}
}

// TestDesktopEnable_AttentionIsTerminal: state attention fails with the
// platform's notice and the needs_reset hint.
func TestDesktopEnable_AttentionIsTerminal(t *testing.T) {
	st := newDesktopState()
	mux := desktopMux(st)
	mux.HandleFunc("POST /instance/i2/desktop", func(w http.ResponseWriter, r *http.Request) {
		st.exists.Store(true)
		st.state.Store("attention")
		st.notice.Store("The Windows account could not be prepared.")
		st.needsRst.Store(true)
		writeJSON(w, 200, map[string]any{"success": true, "password": "attention-one-time-pw"})
	})
	mux.HandleFunc("GET /instance/i2/desktop", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, st.envelope())
	})
	cs := connectSession(t, mux)

	res := callTool(t, cs, "user.instance.desktop.enable", map[string]any{
		"id": "i2", "mode": "managed", "user": "new", "username": "anna",
	})
	if !res.IsError {
		t.Fatalf("attention must fail the enable, got %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "The Windows account could not be prepared.") {
		t.Errorf("error must carry the platform notice: %s", text)
	}
	if !strings.Contains(text, "reset:true") {
		t.Errorf("error must hint the password-reset retry: %s", text)
	}
	if !strings.Contains(text, "rotate it with user.instance.desktop.password") {
		t.Errorf("error must say how to recover the generated password: %s", text)
	}
}

// TestDesktopSettingsAndUpdate: the settings PUT sends the clipboard value and
// the 204 becomes an ok result.
func TestDesktopSettingsAndUpdate(t *testing.T) {
	st := newDesktopState()
	st.exists.Store(true)
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.update", map[string]any{"id": "i1", "clipboard": "both"})
	var out struct {
		OK bool `json:"ok"`
	}
	unmarshalResult(t, res, &out)
	if !out.OK {
		t.Errorf("update result = %s", resultText(t, res))
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.settings) != 1 || st.settings[0]["clipboard"] != "both" {
		t.Errorf("settings body = %v", st.settings)
	}
}

// TestDesktopDisable_ConfirmGated: without confirm the framework refuses
// before any call; with confirm the DELETE runs and the gone-wait converges.
func TestDesktopDisable_ConfirmGated(t *testing.T) {
	st := newDesktopState()
	st.exists.Store(true)
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.disable", map[string]any{"id": "i1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "refusing user.instance.desktop.disable") {
		t.Fatalf("disable without confirm must be refused, got %s", resultText(t, res))
	}
	st.mu.Lock()
	if st.deletes != 0 {
		t.Fatalf("the refusal must not call the API, got %d deletes", st.deletes)
	}
	st.mu.Unlock()

	res = callTool(t, cs, "user.instance.desktop.disable", map[string]any{"id": "i1", "confirm": true})
	var out struct {
		OK bool `json:"ok"`
	}
	unmarshalResult(t, res, &out)
	if !out.OK {
		t.Errorf("disable result = %s", resultText(t, res))
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.deletes != 1 {
		t.Errorf("deletes = %d; want 1", st.deletes)
	}
}

// TestDesktopRetry_ResetFlagAndWait: the retry body carries reset and the tool
// waits for the queued setup to settle.
func TestDesktopRetry_ResetFlagAndWait(t *testing.T) {
	st := newDesktopState()
	st.exists.Store(true)
	st.state.Store("attention")
	st.needsRst.Store(true)
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.retry", map[string]any{"id": "i1", "reset": true})
	var out struct {
		Desktop map[string]any `json:"desktop"`
	}
	unmarshalResult(t, res, &out)
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.retries) != 1 || st.retries[0]["reset"] != true {
		t.Errorf("retry body = %v", st.retries)
	}
	if out.Desktop["state"] != "ready" {
		t.Errorf("retry result state = %v; want the converged ready", out.Desktop["state"])
	}
}

// TestDesktopEndSession_ConfirmGated: the session end is confirm-gated.
func TestDesktopEndSession_ConfirmGated(t *testing.T) {
	st := newDesktopState()
	st.exists.Store(true)
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.end_session", map[string]any{"id": "i1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "refusing user.instance.desktop.end_session") {
		t.Fatalf("end_session without confirm must be refused, got %s", resultText(t, res))
	}
	res = callTool(t, cs, "user.instance.desktop.end_session", map[string]any{"id": "i1", "confirm": true})
	var out struct {
		OK bool `json:"ok"`
	}
	unmarshalResult(t, res, &out)
	if !out.OK {
		t.Errorf("end_session result = %s", resultText(t, res))
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.sessions != 1 {
		t.Errorf("sessions = %d; want 1", st.sessions)
	}
}

// TestDesktopPassword_ReturnedOnce: the server password endpoint returns the
// one-time password.
func TestDesktopPassword_ReturnedOnce(t *testing.T) {
	st := newDesktopState()
	st.exists.Store(true)
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.password", map[string]any{"id": "i1"})
	var out struct {
		Password string `json:"password"`
	}
	unmarshalResult(t, res, &out)
	if out.Password != "rotate-one-time-pw" {
		t.Errorf("password = %q", out.Password)
	}
}

// TestDesktopSetUser_NewAndSame: a new user returns the one-time password;
// the same user returns none.
func TestDesktopSetUser_NewAndSame(t *testing.T) {
	st := newDesktopState()
	st.exists.Store(true)
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.set_user", map[string]any{"id": "i1", "user": "new", "username": "bob"})
	var out struct {
		Password string `json:"password"`
	}
	unmarshalResult(t, res, &out)
	if out.Password != "setuser-one-time-pw" {
		t.Errorf("new user must return the one-time password, got %q", out.Password)
	}

	res = callTool(t, cs, "user.instance.desktop.set_user", map[string]any{"id": "i1", "user": "u1"})
	var out2 struct {
		Password string         `json:"password"`
		Desktop  map[string]any `json:"desktop"`
	}
	unmarshalResult(t, res, &out2)
	if out2.Password != "" {
		t.Errorf("the same user must return no password, got %q", out2.Password)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.setusers) != 2 || st.setusers[0]["user"] != "new" || st.setusers[0]["username"] != "bob" || st.setusers[1]["user"] != "u1" {
		t.Errorf("set-user bodies = %v", st.setusers)
	}
}

// TestDesktopGet_NullDesktopIsNotAnError and the feature-off 404.
func TestDesktopGet_NullDesktopAndFeatureOff(t *testing.T) {
	st := newDesktopState()
	cs := connectSession(t, desktopMux(st))

	res := callTool(t, cs, "user.instance.desktop.get", map[string]any{"id": "i1"})
	var out struct {
		Object map[string]any `json:"object"`
	}
	unmarshalResult(t, res, &out)
	if out.Object["desktop"] != nil {
		t.Errorf("desktop = %v; want null", out.Object["desktop"])
	}
	if out.Object["company_code"] != "abcde-fghij" {
		t.Errorf("envelope flags missing: %v", out.Object)
	}

	// Feature off: every desktop endpoint answers 404 with no hint.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /instance/i9/desktop", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]any{"message": "Not found.", "reason": "not_found"})
	})
	cs = connectSession(t, mux)
	res = callTool(t, cs, "user.instance.desktop.get", map[string]any{"id": "i9"})
	if !res.IsError {
		t.Fatalf("the feature-off 404 must surface as an error, got %s", resultText(t, res))
	}
}

// desktopUserMux wires the per-account desktop endpoints.
func desktopUserMux(rows *atomic.Int32, queries *atomic.Value, bodies *[]map[string]any, mu *sync.Mutex) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /desktops", func(w http.ResponseWriter, r *http.Request) {
		queries.Store(r.URL.RawQuery)
		writeJSON(w, 200, map[string]any{"success": true, "data": []any{
			map[string]any{"id": "d1", "instance_id": "i1", "name": "Office PC", "hostname": "office-pc", "state": "ready", "reachable": true, "in_use": false, "user": "anna", "last_connected_at": nil},
		}, "meta": map[string]any{"current_page": 1, "last_page": 1, "per_page": 15, "total": 1}})
		rows.Add(1)
	})
	mux.HandleFunc("GET /desktop-users", func(w http.ResponseWriter, r *http.Request) {
		queries.Store(r.URL.RawQuery)
		writeJSON(w, 200, map[string]any{"success": true, "data": []any{
			map[string]any{"id": "u1", "username": "anna", "display_name": "Anna", "desktops": 1, "last_login_at": nil, "totp": false, "enabled": true, "can_manage": true},
		}, "meta": map[string]any{"current_page": 1, "last_page": 1, "per_page": 15, "total": 1}})
	})
	mux.HandleFunc("PUT /desktop-users/u1/status", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		*bodies = append(*bodies, body)
		mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /desktop-users/u1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /desktop-users/u2", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 409, map[string]any{"message": "This desktop user still opens: Office PC. Give those desktops to another user or turn desktop access off first.", "reason": "not_allowed"})
	})
	mux.HandleFunc("POST /desktop-users/u1/password", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"success": true, "password": "user-one-time-pw"})
	})
	return mux
}

// TestDesktopLists_FiltersAndRows: both account lists return their rows and
// carry the filters in the query string.
func TestDesktopLists_FiltersAndRows(t *testing.T) {
	var rows atomic.Int32
	var queries atomic.Value
	queries.Store("")
	var bodies []map[string]any
	var mu sync.Mutex
	cs := connectSession(t, desktopUserMux(&rows, &queries, &bodies, &mu))

	res := callTool(t, cs, "user.desktop.list", map[string]any{"state": "ready", "project_id": "unassigned"})
	var out struct {
		Desktops []map[string]any `json:"desktops"`
		Count    int              `json:"count"`
	}
	unmarshalResult(t, res, &out)
	if out.Count != 1 || out.Desktops[0]["instance_id"] != "i1" {
		t.Errorf("desktops = %v", out.Desktops)
	}
	q := queries.Load().(string)
	if !strings.Contains(q, "state=ready") || !strings.Contains(q, "project_id=unassigned") {
		t.Errorf("desktop list query = %q", q)
	}

	res = callTool(t, cs, "user.desktop_user.list", map[string]any{"status": "enabled"})
	var out2 struct {
		DesktopUsers []map[string]any `json:"desktop_users"`
		Count        int              `json:"count"`
	}
	unmarshalResult(t, res, &out2)
	if out2.Count != 1 || out2.DesktopUsers[0]["username"] != "anna" {
		t.Errorf("desktop users = %v", out2.DesktopUsers)
	}
	if !strings.Contains(queries.Load().(string), "status=enabled") {
		t.Errorf("desktop-user list query = %q", queries.Load())
	}
}

// TestDesktopUserActions: set_status sends the flag, delete is confirm-gated
// (and the 409 names the servers), password returns the one-time password.
func TestDesktopUserActions(t *testing.T) {
	var rows atomic.Int32
	var queries atomic.Value
	queries.Store("")
	var bodies []map[string]any
	var mu sync.Mutex
	cs := connectSession(t, desktopUserMux(&rows, &queries, &bodies, &mu))

	res := callTool(t, cs, "user.desktop_user.set_status", map[string]any{"id": "u1", "enabled": false})
	var ok struct {
		OK bool `json:"ok"`
	}
	unmarshalResult(t, res, &ok)
	mu.Lock()
	if len(bodies) != 1 || bodies[0]["enabled"] != false {
		t.Errorf("status body = %v", bodies)
	}
	mu.Unlock()

	res = callTool(t, cs, "user.desktop_user.delete", map[string]any{"id": "u1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "refusing user.desktop_user.delete") {
		t.Fatalf("delete without confirm must be refused, got %s", resultText(t, res))
	}
	res = callTool(t, cs, "user.desktop_user.delete", map[string]any{"id": "u1", "confirm": true})
	unmarshalResult(t, res, &ok)
	if !ok.OK {
		t.Errorf("delete result = %s", resultText(t, res))
	}

	// The 409 of a user who still opens desktops names the servers.
	res = callTool(t, cs, "user.desktop_user.delete", map[string]any{"id": "u2", "confirm": true})
	if !res.IsError || !strings.Contains(resultText(t, res), "still opens") {
		t.Errorf("the 409 must carry the panel sentence, got %s", resultText(t, res))
	}

	res = callTool(t, cs, "user.desktop_user.password", map[string]any{"id": "u1"})
	var pw struct {
		Password string `json:"password"`
	}
	unmarshalResult(t, res, &pw)
	if pw.Password != "user-one-time-pw" {
		t.Errorf("password = %q", pw.Password)
	}
}

// createDesktopMux wires the server-create flow: phase 1 (recording the body),
// deploy, task poll and SHOW.
func createDesktopMux(bodies *[]map[string]any, mu *sync.Mutex, createStatus int, createResp map[string]any) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /cloud-service/instances", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		*bodies = append(*bodies, body)
		mu.Unlock()
		if createStatus != 200 {
			writeJSON(w, createStatus, createResp)
			return
		}
		writeJSON(w, 200, createResp)
	})
	mux.HandleFunc("POST /instance/i1/deploy", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"success": true, "task_id": "t1"})
	})
	mux.HandleFunc("GET /instance/i1/task/t1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"logs": []any{}, "task": map[string]any{"id": "t1", "status": "completed", "progress": 100}})
	})
	mux.HandleFunc("GET /instance/i1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"id": "i1", "display_name": "web-01", "status": 1, "deployed": 1, "task_running": false})
	})
	return mux
}

// TestInstanceCreate_SecurityGroupIDs: the phase-1 body carries the UUIDs and
// the over-limit refusal surfaces with nothing deployed.
func TestInstanceCreate_SecurityGroupIDs(t *testing.T) {
	var bodies []map[string]any
	var mu sync.Mutex
	mux := createDesktopMux(&bodies, &mu, 200, map[string]any{
		"success": true, "instance": map[string]any{"id": "i1"},
	})
	cs := connectSession(t, mux)

	res := callTool(t, cs, "user.instance.create", map[string]any{
		"location_id": "l", "plan_id": "p", "image_id": "img",
		"security_group_ids": []any{"sg1", "sg2"},
	})
	var out struct {
		Instance map[string]any `json:"instance"`
	}
	unmarshalResult(t, res, &out)
	mu.Lock()
	sgs, _ := bodies[0]["security_group_ids"].([]any)
	mu.Unlock()
	if len(sgs) != 2 || sgs[0] != "sg1" || sgs[1] != "sg2" {
		t.Errorf("phase-1 security_group_ids = %v", bodies[0]["security_group_ids"])
	}

	// Over the limit: 422 max_security_groups_exceeded, nothing created.
	var bodies2 []map[string]any
	var mu2 sync.Mutex
	mux2 := createDesktopMux(&bodies2, &mu2, 422, map[string]any{
		"success": false, "reason": "max_security_groups_exceeded", "message": "A server can attach at most 10 security groups.",
	})
	cs2 := connectSession(t, mux2)
	eleven := make([]any, 11)
	for i := range eleven {
		eleven[i] = "sg"
	}
	res = callTool(t, cs2, "user.instance.create", map[string]any{
		"location_id": "l", "plan_id": "p", "image_id": "img", "security_group_ids": eleven,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "max_security_groups_exceeded") {
		t.Errorf("the refusal must surface with its reason, got %s", resultText(t, res))
	}
}

// TestInstanceCreate_DesktopObject: a create with the desktop object sends
// image_id + desktop in phase 1, returns the create-time desktop (with the
// ONE-TIME password) in the result, and never logs it anywhere else.
func TestInstanceCreate_DesktopObject(t *testing.T) {
	var bodies []map[string]any
	var mu sync.Mutex
	mux := createDesktopMux(&bodies, &mu, 200, map[string]any{
		"success": true, "message": "Instance created",
		"instance": map[string]any{"id": "i1"},
		"desktop":  map[string]any{"state": "preparing", "password": "create-one-time-pw"},
	})
	cs := connectSession(t, mux)

	res := callTool(t, cs, "user.instance.create", map[string]any{
		"location_id": "l", "plan_id": "p", "image_id": "img",
		"desktop": map[string]any{"mode": "managed", "user": "new", "username": "anna"},
	})
	var out struct {
		Instance map[string]any `json:"instance"`
		Desktop  map[string]any `json:"desktop"`
	}
	unmarshalResult(t, res, &out)
	if out.Instance["id"] != "i1" {
		t.Errorf("instance = %v", out.Instance)
	}
	if out.Desktop["password"] != "create-one-time-pw" || out.Desktop["state"] != "preparing" {
		t.Errorf("desktop = %v; want the create-time desktop with the one-time password", out.Desktop)
	}
	mu.Lock()
	defer mu.Unlock()
	if bodies[0]["image_id"] != "img" {
		t.Errorf("phase 1 must carry image_id for the Windows decision: %v", bodies[0])
	}
	desk, _ := bodies[0]["desktop"].(map[string]any)
	if desk == nil || desk["mode"] != "managed" || desk["user"] != "new" || desk["username"] != "anna" {
		t.Errorf("phase-1 desktop = %v", bodies[0]["desktop"])
	}
}

// TestInstanceCreate_DesktopWithoutImageRefusedLocally: the tool refuses a
// desktop without image_id before any call (the platform would answer 422
// invalid_request).
func TestInstanceCreate_DesktopWithoutImageRefusedLocally(t *testing.T) {
	var bodies []map[string]any
	var mu sync.Mutex
	cs := connectSession(t, createDesktopMux(&bodies, &mu, 200, map[string]any{"success": true, "instance": map[string]any{"id": "i1"}}))

	res := callTool(t, cs, "user.instance.create", map[string]any{
		"location_id": "l", "plan_id": "p", "image_id": "",
		"desktop": map[string]any{"mode": "managed", "user": "new", "username": "anna"},
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "requires image_id") {
		t.Fatalf("want the local refusal, got %s", resultText(t, res))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 0 {
		t.Errorf("the refusal must happen before any call, got %d creates", len(bodies))
	}
}

// TestInstanceCreate_DesktopSetupFailureNeverFailsCreate: the platform returns
// no desktop object when queuing the setup failed; the server create still
// succeeds and the result simply carries no desktop.
func TestInstanceCreate_DesktopSetupFailureNeverFailsCreate(t *testing.T) {
	var bodies []map[string]any
	var mu sync.Mutex
	mux := createDesktopMux(&bodies, &mu, 200, map[string]any{
		"success": true, "instance": map[string]any{"id": "i1"}, // no desktop key
	})
	cs := connectSession(t, mux)

	res := callTool(t, cs, "user.instance.create", map[string]any{
		"location_id": "l", "plan_id": "p", "image_id": "img",
		"desktop": map[string]any{"mode": "managed", "user": "new", "username": "anna"},
	})
	var out struct {
		Instance map[string]any `json:"instance"`
		Desktop  map[string]any `json:"desktop"`
	}
	unmarshalResult(t, res, &out)
	if out.Instance["id"] != "i1" {
		t.Errorf("the create must succeed: %v", out.Instance)
	}
	if out.Desktop != nil {
		t.Errorf("desktop = %v; want absent when the setup failed to queue", out.Desktop)
	}
}
