package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hypervisor-io/iaas-mcp-server/internal/iaasauth"
	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

func writeEndpoint(url string) iaasauth.RawAPISource {
	return func(context.Context) (string, string, time.Duration, bool, error) {
		return url, "test", time.Second, false, nil
	}
}

func TestSingleWriteNeverReplaysCertificate(t *testing.T) {
	for _, status := range []int{307, 308} {
		var count atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if count.Add(1) == 1 {
				w.Header().Set("Location", "/sink")
				w.WriteHeader(status)
				return
			}
			fmt.Fprint(w, "{}")
		}))
		_, err := panelWriteOnce(context.Background(), writeEndpoint(server.URL), "PUT", "/certificate/example", map[string]string{"key": "fixture"})
		server.Close()
		if err == nil || count.Load() != 1 {
			t.Errorf("redirect %d: requests %d, error %v", status, count.Load(), err)
		}
	}
}

func TestSingleWritePreservesRefusalAndWait(t *testing.T) {
	for _, tc := range []struct {
		status       int
		body, reason string
	}{
		{403, "{\"error_code\":\"account_locked\"}", "account_locked"},
		{429, "{\"reason\":\"busy\"}", "busy"},
	} {
		resp := &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {"17"}}}
		var e *client.APIError
		if !errors.As(panelResponseError(resp, []byte(tc.body)), &e) || e.Reason != tc.reason || e.RetryAfter != 17*time.Second {
			t.Errorf("refusal %d lost reason or retry delay: %#v", tc.status, e)
		}
	}
}

func TestTrimMigrationIdentifiersBeforeSubmission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["target_node"] != "pve2" || r.URL.Path != "/v1/instance/abc/proxmox-migrate" {
			t.Errorf("unexpected destination %s, %v", r.URL.Path, body)
		}
		fmt.Fprint(w, "{\"success\":true,\"data\":{\"task_id\":\"task-1\",\"target_node\":\"pve2\"}}")
	}))
	defer server.Close()
	out, err := adminMigrateInstance(context.Background(), writeEndpoint(server.URL), AdminMigrateInput{InstanceID: " abc ", TargetNode: " pve2 "})
	if err != nil || out.TaskID != "task-1" || out.TargetNode != "pve2" {
		t.Fatalf("acknowledgement lost: %#v %v", out, err)
	}
}

func TestSingleWriteAccountRefusalHasNoIPLockHint(t *testing.T) {
	for _, reason := range []string{"account_suspended", "account_inactive", "account_locked"} {
		resp := &http.Response{StatusCode: 403, Header: http.Header{}}
		var e *client.APIError
		if !errors.As(panelResponseError(resp, []byte(`{"reason":"`+reason+`","message":"Account refused."}`)), &e) {
			t.Fatalf("%s: not an API error", reason)
		}
		if e.Message != "Account refused." || strings.Contains(e.Message, "IP") {
			t.Errorf("%s: message %q carries a misleading hint", reason, e.Message)
		}
	}
	// Any other 403 or 401 keeps the hint.
	for _, status := range []int{401, 403} {
		resp := &http.Response{StatusCode: status, Header: http.Header{}}
		var e *client.APIError
		if !errors.As(panelResponseError(resp, []byte(`{"reason":"forbidden","message":"No."}`)), &e) || !strings.Contains(e.Message, "IP-locked") {
			t.Errorf("status %d lost the IP-lock hint: %#v", status, e)
		}
	}
}

func TestSingleWriteZeroTimeoutGetsFiniteDefault(t *testing.T) {
	if panelWriteDefaultTimeout != 30*time.Second {
		t.Fatalf("default %v differs from the shared client default", panelWriteDefaultTimeout)
	}
	for _, in := range []time.Duration{0, -time.Second} {
		if got := panelWriteTimeout(in); got != panelWriteDefaultTimeout {
			t.Errorf("timeout %v became %v, want the default", in, got)
		}
	}
	if got := panelWriteTimeout(5 * time.Second); got != 5*time.Second {
		t.Errorf("an explicit timeout was changed to %v", got)
	}
}

func TestMigrateRejectsBandwidthLimitAboveInt64(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer server.Close()
	over := uint64(math.MaxInt64) + 1
	_, err := adminMigrateInstance(context.Background(), writeEndpoint(server.URL), AdminMigrateInput{InstanceID: "a", TargetNode: "b", Bwlimit: &over})
	if err == nil || !strings.Contains(err.Error(), "bwlimit") || hits.Load() != 0 {
		t.Fatalf("expected a bwlimit error before sending, got %v after %d requests", err, hits.Load())
	}
	max := uint64(math.MaxInt64)
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["bwlimit"] == nil {
			t.Errorf("bwlimit at the maximum was dropped: %v", body)
		}
		fmt.Fprint(w, "{\"success\":true,\"data\":{\"task_id\":\"t\",\"target_node\":\"b\"}}")
	}))
	defer server2.Close()
	if _, err := adminMigrateInstance(context.Background(), writeEndpoint(server2.URL), AdminMigrateInput{InstanceID: "a", TargetNode: "b", Bwlimit: &max}); err != nil {
		t.Fatalf("maximum bwlimit refused: %v", err)
	}
}

func TestSingleWriteRetryAfterCapsOverflow(t *testing.T) {
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{
		{"18446744073709551616", 24 * time.Hour},
		{"99999999999999999999999", 24 * time.Hour},
		{"100000", 24 * time.Hour},
		{"17", 17 * time.Second},
		{"123abc", 0},
		{"-5", 0},
		{"", 0},
	} {
		if got := singleWriteRetryAfter(tc.header, now); got != tc.want {
			t.Errorf("singleWriteRetryAfter(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}
