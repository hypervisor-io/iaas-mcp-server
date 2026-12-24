package tools_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

// A release uses the same byte-for-byte copy as Master and the provider.
const expectedManifestSha256 = "5b109428bf570f1bc32f4923a69d1e4f5f711b19d8a166488e5fe3d0c43d3ada"

func TestManifestSyncGuard(t *testing.T) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != expectedManifestSha256 {
		t.Fatalf("MCP manifest differs from the pinned Master manifest (%s). Sync both clients and update both SHA-256 pins.", got)
	}
}
