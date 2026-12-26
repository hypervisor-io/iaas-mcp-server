package tools_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

// A release uses the same byte-for-byte copy as Master and the provider.
const expectedManifestSha256 = "fb302633da5496355ce2fc7249f4637e2aa590b6f851e54432ede79c123a7c6b"

func TestManifestSyncGuard(t *testing.T) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != expectedManifestSha256 {
		t.Fatalf("MCP manifest differs from the pinned Master manifest (%s). Sync both clients and update both SHA-256 pins.", got)
	}
}
