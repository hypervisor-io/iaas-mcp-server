package tools

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hypervisor-io/iaas-mcp-server/internal/iaasauth"
	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// panelWriteDefaultTimeout matches config.DefaultRequestTimeout, the shared client's default.
const panelWriteDefaultTimeout = 30 * time.Second

// panelAccountStateReasons are typed refusals about the account itself. Registering the token from another IP address
// cannot clear them, so the IP-lock hint would mislead.
var panelAccountStateReasons = map[string]bool{
	"account_suspended": true,
	"account_inactive":  true,
	"account_locked":    true,
}

// panelWriteTimeout gives a zero or negative timeout the default: net/http reads zero as "no limit", and a write that
// hangs must still end.
func panelWriteTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return panelWriteDefaultTimeout
	}
	return timeout
}

// panelWriteOnce is for writes the pinned client cannot send without a
// possible replay. Use the normal per-request authentication and API errors.
func panelWriteOnce(ctx context.Context, raw iaasauth.RawAPISource, method, path string, body any) (map[string]any, error) {
	if raw == nil {
		return nil, fmt.Errorf("panel write transport not configured")
	}

	endpoint, token, timeout, insecure, err := raw(ctx)
	if err != nil {
		return nil, fmt.Errorf("authentication required: %w", err)
	}

	var reqBody io.Reader
	if body != nil {
		encoded, marshalErr := json.Marshal(body)
		if marshalErr != nil {
			return nil, fmt.Errorf("marshalling request body: %w", marshalErr)
		}
		reqBody = bytes.NewReader(encoded)
	}

	fullURL := strings.TrimRight(endpoint, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, fullURL, reqBody)
	if err != nil {
		return nil, fmt.Errorf("building request %s %s: %w", method, fullURL, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	timeout = panelWriteTimeout(timeout)
	// These writes must never be replayed, including a PUT carrying a private key.
	httpClient := &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if insecure {
		base, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil, fmt.Errorf("default HTTP transport does not support custom TLS settings")
		}
		transport := base.Clone()
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		transport.TLSClientConfig.InsecureSkipVerify = true //nolint:gosec // explicit operator opt-in
		httpClient.Transport = transport
		defer transport.CloseIdleConnections()
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request %s %s: %w", method, fullURL, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}

	if apiErr := panelResponseError(resp, data); apiErr != nil {
		return nil, apiErr
	}

	var top map[string]any
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return top, nil
}

// Preserve API errors and validation fields for the common MCP error mapper.
func panelResponseError(resp *http.Response, body []byte) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	apiErr := &client.APIError{
		Status:     resp.StatusCode,
		RequestID:  resp.Header.Get("X-Request-Id"),
		RetryAfter: singleWriteRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}

	var parsed struct {
		Reason  string                     `json:"reason"`
		Code    string                     `json:"error_code"`
		Message string                     `json:"message"`
		Error   string                     `json:"error"`
		Errors  map[string]json.RawMessage `json:"errors"`
	}
	_ = json.Unmarshal(body, &parsed)

	apiErr.Reason = parsed.Reason
	if apiErr.Reason == "" {
		apiErr.Reason = parsed.Code
	}

	msg := parsed.Message
	if msg == "" {
		msg = parsed.Error
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
	}

	switch resp.StatusCode {
	case http.StatusUnprocessableEntity:
		apiErr.Message = msg
		if len(parsed.Errors) > 0 {
			fieldErrs := make(map[string][]string, len(parsed.Errors))
			keys := make([]string, 0, len(parsed.Errors))
			for field := range parsed.Errors {
				keys = append(keys, field)
			}
			sort.Strings(keys)
			for _, field := range keys {
				var msgs []string
				if err := json.Unmarshal(parsed.Errors[field], &msgs); err == nil {
					fieldErrs[field] = msgs
				}
			}
			apiErr.FieldErrors = fieldErrs
		}
	case http.StatusUnauthorized, http.StatusForbidden:
		if panelAccountStateReasons[apiErr.Reason] {
			apiErr.Message = msg
			break
		}
		apiErr.Message = msg + "; check that your token is registered from this IP address (tokens are IP-locked), " +
			"the token is enabled and not expired, and has the required scope / subuser permission"
	default:
		apiErr.Message = msg
	}

	return apiErr
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Match the shared client's cap for both delta seconds and an HTTP date.
func singleWriteRetryAfter(header string, now time.Time) time.Duration {
	const limit = 24 * time.Hour
	v := strings.TrimSpace(header)
	if isAllDigits(v) {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n > uint64(limit/time.Second) {
			return limit
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(limit, max(time.Duration(0), t.Sub(now)))
	}
	return 0
}
