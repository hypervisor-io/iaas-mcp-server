package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
