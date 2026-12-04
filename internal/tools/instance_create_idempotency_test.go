package tools_test

import (
	"net/http"
	"sync"
	"testing"
)

// 3397-CREATE-IDEM: user.instance.create sends an Idempotency-Key on the phase 1
// create (POST /cloud-service/instances): a fresh key per tool call, or the
// caller's own idempotency_key, so a replayed call is deduplicated by the panel.
func TestInstanceCreate_SendsAnIdempotencyKeyPerToolCall(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /cloud-service/instances", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		// A refusal stops the flow after phase 1: only the header is under test.
		writeJSON(w, 422, map[string]any{"success": false, "reason": "no_capacity", "message": "no capacity"})
	})
	cs := connectSession(t, mux)
	args := map[string]any{"location_id": "l", "plan_id": "p", "image_id": "i"}

	callTool(t, cs, "user.instance.create", args)
	callTool(t, cs, "user.instance.create", args)
	withKey := map[string]any{"location_id": "l", "plan_id": "p", "image_id": "i", "idempotency_key": "caller-key-7"}
	callTool(t, cs, "user.instance.create", withKey)

	mu.Lock()
	defer mu.Unlock()
	if len(keys) != 3 {
		t.Fatalf("want 3 creates, got %q", keys)
	}
	if keys[0] == "" || keys[1] == "" || keys[0] == keys[1] {
		t.Errorf("each tool call needs its own non-empty key, got %q", keys[:2])
	}
	if keys[2] != "caller-key-7" {
		t.Errorf("the caller key must be sent as given, got %q", keys[2])
	}
}
