package tools_test

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func vpcRefusingMock(reason string, calls *int32) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /vpcs", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"success": false, "reason": reason, "message": "This network cannot be created right now.",
		})
	})
	return mux
}

// vpc_network_unavailable is a lasting refusal: the call is sent once (no 5xx replay)
// and the error tells the agent not to repeat it.
func TestVPCCreate_networkUnavailableIsNotRetried(t *testing.T) {
	var calls int32
	cs := connectSession(t, vpcRefusingMock("vpc_network_unavailable", &calls))
	res := callTool(t, cs, "user.vpc.create", map[string]any{"name": "prod", "cidr": "10.0.0.0/24", "location_id": "loc-1"})
	if !res.IsError {
		t.Fatalf("want an error result")
	}
	text := resultText(t, res)
	if !strings.Contains(text, "vpc_network_unavailable") || !strings.Contains(text, "retrying will not help") || !strings.Contains(text, "contact support") {
		t.Errorf("hint missing: %q", text)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("calls = %d, want 1", got)
	}
}

// vpc_sdn_sync_failed is transient: the shared client replays it a bounded number of times
// and the error says to repeat once.
func TestVPCCreate_sdnSyncFailedIsRetryableAndBounded(t *testing.T) {
	var calls int32
	cs := connectSession(t, vpcRefusingMock("vpc_sdn_sync_failed", &calls))
	res := callTool(t, cs, "user.vpc.create", map[string]any{"name": "prod", "cidr": "10.0.0.0/24", "location_id": "loc-1"})
	if !res.IsError {
		t.Fatalf("want an error result")
	}
	if text := resultText(t, res); !strings.Contains(text, "vpc_sdn_sync_failed, retryable") {
		t.Errorf("hint missing: %q", text)
	}
	if got := atomic.LoadInt32(&calls); got < 2 || got > 4 {
		t.Errorf("calls = %d, want a bounded replay (2..4)", got)
	}
}
