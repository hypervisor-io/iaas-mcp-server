package tools_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

// A release uses the same byte-for-byte copy as Master and the provider.
const expectedManifestSha256 = "2d68821254726a3e521e55e8245e27080e87286fc11639d3119bb36f10d6ddae"

func TestManifestSyncGuard(t *testing.T) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != expectedManifestSha256 {
		t.Fatalf("MCP manifest differs from the pinned Master manifest (%s). Sync both clients and update both SHA-256 pins.", got)
	}
}
