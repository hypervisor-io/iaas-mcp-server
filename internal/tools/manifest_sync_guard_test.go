package tools_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

// A release uses the same byte-for-byte copy as Master and the provider.
const expectedManifestSha256 = "0ca461319e5a3466da93758a1c1867dd6a1293415e041a8a0c60c6789a27fce1"

func TestManifestSyncGuard(t *testing.T) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != expectedManifestSha256 {
		t.Fatalf("MCP manifest differs from the pinned Master manifest (%s). Sync both clients and update both SHA-256 pins.", got)
	}
}
