package main

import (
	"regexp"
	"testing"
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

	dir := t.TempDir()
	for range 2 {
		newRootCommandAt(dir)
	}
	for pattern, count := range counts {
		t.Errorf("building two command trees compiled flag pattern %q %d times, want none after package initialization", pattern, count)
	}
}
