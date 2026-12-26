package tools

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type writeDeadlineProbe struct {
	deadline time.Time
}

func (p *writeDeadlineProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	p.deadline, _ = r.Context().Deadline()
	return nil, errors.New("end of offline deadline probe")
}

// Check the request sent to the transport. A standalone timeout helper can
// return the right duration while the HTTP client still runs without a limit.
func TestPanelWriteOnceAppliesDeadlineToTheActualRequest(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, tc := range []struct{ supplied, want time.Duration }{
		{0, 30 * time.Second},
		{-1, 30 * time.Second},
		{5 * time.Second, 5 * time.Second},
	} {
		probe := new(writeDeadlineProbe)
		http.DefaultTransport = probe
		source := func(context.Context) (string, string, time.Duration, bool, error) {
			return "https://panel.invalid", "fixture", tc.supplied, false, nil
		}
		before := time.Now()
		_, _ = panelWriteOnce(context.Background(), source, http.MethodPost, "/example", nil)
		if probe.deadline.Before(before.Add(tc.want)) || probe.deadline.After(time.Now().Add(tc.want)) {
			t.Errorf("timeout %v: request did not have the expected %v deadline", tc.supplied, tc.want)
		}
	}
}
