package tools_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

// A release uses the same byte-for-byte copy as Master and the provider.
const expectedManifestSha256 = "f31e7c39093392fc98c17d0fcd12934b62ce666e53bca44309fa54d23a76534d"

func TestManifestSyncGuard(t *testing.T) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != expectedManifestSha256 {
		t.Fatalf("MCP manifest differs from the pinned Master manifest (%s). Sync both clients and update both SHA-256 pins.", got)
	}
}
