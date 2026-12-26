package tools_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hypervisor-io/iaas-mcp-server/internal/tools"
)

func staticIPMock() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /static-ips/allocate", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": true,
			"static_ip": map[string]any{
				"id": "sip-1", "status": "allocated",
				"ip": map[string]any{"ip": "203.0.113.5"},
			},
		})
	})
	mux.HandleFunc("GET /static-ips", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"current_page": 1, "last_page": 1,
			"data": []any{
				map[string]any{"id": "sip-1", "status": "allocated"},
				map[string]any{"id": "sip-2", "status": "attached"},
			},
		})
	})
	mux.HandleFunc("DELETE /static-ip/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "released"})
	})
	return mux
}

func TestStaticIP_AllocateListGet(t *testing.T) {
	cs := connectSession(t, staticIPMock())

	res := callTool(t, cs, "user.static_ip.allocate", map[string]any{
		"ip_id": "pool-1", "location_id": "hg-1",
	})
	var alloc tools.StaticIPResult
	unmarshalResult(t, res, &alloc)
	if alloc.StaticIP["id"] != "sip-1" {
		t.Fatalf("allocate id = %v, want sip-1", alloc.StaticIP["id"])
	}

	res = callTool(t, cs, "user.static_ip.list", map[string]any{})
	var list tools.StaticIPListResult
	unmarshalResult(t, res, &list)
	if list.Count != 2 {
		t.Errorf("list count = %d, want 2", list.Count)
	}

	// get uses list-and-filter (no SHOW route).
	res = callTool(t, cs, "user.static_ip.get", map[string]any{"id": "sip-2"})
	var got tools.StaticIPResult
	unmarshalResult(t, res, &got)
	if got.StaticIP["id"] != "sip-2" {
		t.Errorf("get id = %v, want sip-2", got.StaticIP["id"])
	}

	// get of an unknown id maps to not found (client synthesizes a 404).
	res = callTool(t, cs, "user.static_ip.get", map[string]any{"id": "nope"})
	if !res.IsError || !strings.Contains(resultText(t, res), "not found") {
		t.Errorf("get unknown: want not found, got %q", resultText(t, res))
	}
}

func TestStaticIP_DeallocateConfirmGate(t *testing.T) {
	cs := connectSession(t, staticIPMock())
	res := callTool(t, cs, "user.static_ip.deallocate", map[string]any{"id": "sip-1"})
	if !res.IsError || !strings.Contains(resultText(t, res), "confirm") {
		t.Fatalf("deallocate without confirm should refuse; got %q", resultText(t, res))
	}
	res = callTool(t, cs, "user.static_ip.deallocate", map[string]any{"id": "sip-1", "confirm": true})
	var del tools.DeleteResult
	unmarshalResult(t, res, &del)
	if !del.Deleted {
		t.Errorf("confirmed deallocate did not succeed")
	}
}

func TestStaticIP_AllocateRefusals(t *testing.T) {
	cases := []struct {
		name, reason, want string
		status             int
	}{
		{"credit limit", "credit_limit_reached", "pay the open invoice or ask for a higher limit", 422},
		{"insufficient", "insufficient_credit", "not enough credit, top up", 422},
		{"legacy 200", "", "Credit limit reached.", 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			mux := http.NewServeMux()
			mux.HandleFunc("POST /static-ips/allocate", func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&calls, 1)
				body := map[string]any{"success": false, "message": "Credit limit reached."}
				if tc.reason != "" {
					body["reason"] = tc.reason
				}
				writeJSON(w, tc.status, body)
			})
			cs := connectSession(t, mux)
			res := callTool(t, cs, "user.static_ip.allocate", map[string]any{"ip_id": "p", "location_id": "g"})
			if !res.IsError || !strings.Contains(resultText(t, res), tc.want) {
				t.Fatalf("want error with %q, got %q", tc.want, resultText(t, res))
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Errorf("calls = %d, want 1", n)
			}
		})
	}
}

// ip_id is deprecated and optional: without it the allocate body carries no ip_id.
func TestStaticIP_AllocateWithoutIPID(t *testing.T) {
	var body atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("POST /static-ips/allocate", func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		body.Store(m)
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "static_ip": map[string]any{"id": "sip-9"}})
	})
	cs := connectSession(t, mux)

	res := callTool(t, cs, "user.static_ip.allocate", map[string]any{"location_id": "hg-1"})
	if res.IsError {
		t.Fatalf("allocate without ip_id failed: %s", resultText(t, res))
	}
	got, _ := body.Load().(map[string]any)
	if _, present := got["ip_id"]; present {
		t.Errorf("body must not carry ip_id when it is not given: %v", got)
	}
	if got["location_id"] != "hg-1" {
		t.Errorf("location_id = %v", got["location_id"])
	}
}
