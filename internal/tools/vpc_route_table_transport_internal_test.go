package tools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

func TestVPCRoutingTransportPreservesTypedNonJSONErrors(t *testing.T) {
	for _, status := range []int{403, 404, 409, 422, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Request-Id", "request-1")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("upstream failure"))
		}))
		raw := func(context.Context) (string, string, time.Duration, bool, error) {
			return server.URL, "test", time.Second, false, nil
		}
		_, err := vpcRoutingRequest(context.Background(), raw, http.MethodGet, "/vpc/v/route-tables/t", nil)
		var api *client.APIError
		if !errors.As(err, &api) || api.Status != status || api.RequestID != "request-1" || client.IsNotFound(err) != (status == 404) {
			t.Fatalf("status=%d err=%v", status, err)
		}
		server.Close()
	}
}
