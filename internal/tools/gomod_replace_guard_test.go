package tools_test

// Guard for go.mod: fails when a `replace` directive points at a relative or
// absolute filesystem path (a target starting with "." or "/"). Such a replace
// makes the build depend on a directory next to the checkout: a build from a
// clean clone fails, and a release binary silently embeds whatever that
// directory holds. Require a published module version (a tag or a
// pseudo-version) instead.

import (
	"os"
	"strings"
	"testing"
)

// goModPath is the repo-root go.mod relative to this package's test working
// directory (internal/tools).
const goModPath = "../../go.mod"

func TestGoModReplaceGuard(t *testing.T) {
	raw, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("reading %s: %v", goModPath, err)
	}

	inReplaceBlock := false
	for lineNo, line := range strings.Split(string(raw), "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}

		switch {
		case fields[0] == "replace" && len(fields) == 1:
			t.Fatalf("%s:%d: bare `replace` keyword; expected `replace (` block or single-line form", goModPath, lineNo+1)
		case fields[0] == "replace" && fields[1] == "(":
			inReplaceBlock = true
		case fields[0] == "replace":
			checkReplaceTarget(t, goModPath, lineNo+1, fields[1:])
		case fields[0] == ")" && inReplaceBlock:
			inReplaceBlock = false
		case inReplaceBlock:
			checkReplaceTarget(t, goModPath, lineNo+1, fields)
		}
	}
}

// checkReplaceTarget inspects one replace entry (`old [v] => new [v]`) and
// fails the test when the replacement target is a filesystem path.
func checkReplaceTarget(t *testing.T, path string, lineNo int, fields []string) {
	t.Helper()
	for i, f := range fields {
		if f != "=>" || i+1 >= len(fields) {
			continue
		}
		target := fields[i+1]
		if strings.HasPrefix(target, ".") || strings.HasPrefix(target, "/") {
			t.Fatalf(
				"%s:%d: replace directive targets a local filesystem path (%q); a local replace breaks builds outside this workspace and must not be committed.\nRequire a published module version instead.",
				path, lineNo, target,
			)
		}
		return
	}
}
