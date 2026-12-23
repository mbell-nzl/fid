package main

import (
	"regexp"
	"testing"

	"github.com/mbell-nzl/fid/internal/modelid"
)

//nolint:paralleltest // Observes calls through the package's flag pattern compiler.
func TestFlagPatternsCompileOnce(t *testing.T) {
	compile := compileFlagPattern
	t.Cleanup(func() { compileFlagPattern = compile })
	counts := make(map[string]int)
	compileFlagPattern = func(pattern string) *regexp.Regexp {
		counts[pattern]++
		return compile(pattern)
	}

	// Replay the package initializer with the counting compiler installed.
	newStringFlagDomains()
	for pattern, count := range counts {
		limit := 1
		if pattern == modelid.Pattern {
			// modelid.Valid already has a compiled matcher for this pattern.
			limit = 0
		}
		if count > limit {
			t.Errorf("initializing flag domains compiled flag pattern %q %d times, want at most %d", pattern, count, limit)
		}
	}
	clear(counts)

	dir := t.TempDir()
	for range 2 {
		newRootCommandAt(dir)
	}
	for pattern, count := range counts {
		t.Errorf("building two command trees compiled flag pattern %q %d times, want none after package initialization", pattern, count)
	}
}
