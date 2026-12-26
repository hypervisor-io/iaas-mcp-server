package tools_test

import (
	"os"
	"strings"
	"testing"
)

// A source-snapshot regression: no Git metadata, writes or external services.
func TestLocationChangelog(t *testing.T) {
	data, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"slugs", "location UUIDs", "user.image.list", "location_id", "case-insensitively", "hypervisor_group_id", "request or response"} {
		if !strings.Contains(string(data), text) {
			t.Errorf("location changelog missing %q", text)
		}
	}
}
