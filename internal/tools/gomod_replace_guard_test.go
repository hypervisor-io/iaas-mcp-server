package tools_test

// Guard for go.mod: fails when a `replace` directive points at a relative or
// absolute filesystem path (a target starting with "." or "/"). Such a replace
// makes the build depend on a directory next to the checkout: a build from a
// clean clone fails, and a release binary silently embeds whatever that
// directory holds. Require a published module version (a tag or a
// pseudo-version) instead.

import (
	"fmt"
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

	for _, bad := range badReplaceLines(string(raw)) {
		t.Errorf("%s:%s; a local replace breaks builds outside this workspace and must not be committed.\nRequire a published module version instead.", goModPath, bad)
	}
}

// badReplaceLines walks go.mod text and returns one "line: reason" entry for
// each replace line that the guard refuses.
func badReplaceLines(gomod string) []string {
	var bad []string
	check := func(lineNo int, fields []string) {
		for i, f := range fields {
			if f == "=>" && i+1 < len(fields) {
				if isLocalReplaceTarget(fields[i+1]) {
					bad = append(bad, fmt.Sprintf("%d: replace directive targets a local filesystem path (%s)", lineNo, fields[i+1]))
				}
				return
			}
		}
	}

	inReplaceBlock := false
	for i, line := range strings.Split(gomod, "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}

		switch {
		case fields[0] == "replace" && len(fields) == 1:
			bad = append(bad, fmt.Sprintf("%d: bare `replace` keyword; expected `replace (` block or single-line form", i+1))
		case fields[0] == "replace" && fields[1] == "(":
			inReplaceBlock = true
		case fields[0] == "replace":
			check(i+1, fields[1:])
		case fields[0] == ")" && inReplaceBlock:
			inReplaceBlock = false
		case inReplaceBlock:
			check(i+1, fields)
		}
	}
	return bad
}

// isLocalReplaceTarget reports whether a replace target is a filesystem path.
// go.mod allows the path to be quoted with double quotes or back quotes. Only
// the opening quote is removed, because a quoted path with a space reaches this
// function cut at the space, without its closing quote.
func isLocalReplaceTarget(target string) bool {
	if target != "" && (target[0] == '"' || target[0] == '`') {
		target = target[1:]
	}
	return strings.HasPrefix(target, ".") || strings.HasPrefix(target, "/")
}

func TestIsLocalReplaceTarget(t *testing.T) {
	cases := []struct {
		target string
		want   bool
	}{
		{`../dep`, true},
		{`./dep`, true},
		{`/abs/dep`, true},
		{`"../dep"`, true},
		{`"./dep"`, true},
		{`"/abs/dep"`, true},
		{"`../dep`", true},
		{`"../my`, true},
		{`example.com/dep`, false},
		{`example.com/some.dep`, false},
		{``, false},
	}
	for _, c := range cases {
		if got := isLocalReplaceTarget(c.target); got != c.want {
			t.Errorf("isLocalReplaceTarget(%q) = %v, want %v", c.target, got, c.want)
		}
	}
}

func TestBadReplaceLinesQuotedPaths(t *testing.T) {
	gomod := `module example.com/m

replace example.com/single => "../single"

replace (
	example.com/block v1.0.0 => "./block"
	example.com/fine => example.com/dep v1.2.3
)
`
	got := badReplaceLines(gomod)
	if len(got) != 2 || !strings.HasPrefix(got[0], "3:") || !strings.HasPrefix(got[1], "6:") {
		t.Errorf("badReplaceLines = %q, want the quoted replaces on lines 3 and 6", got)
	}
}
