// Package leaktest checks human output for leaked implementation vocabulary.
// Only test files import it; JSON and verbose diagnostics are outside its scope.
package leaktest

import "regexp"

// Every human-output test shares this one pattern. It names only words that
// have no meaning in fid since the kernel went; "claim", "run" and "attempt"
// are ordinary fid English (`fid next --claim`, a check that runs) and were
// dropped on Mark's decision of 2026-11-23.
var kernelWords = regexp.MustCompile(`(?i)\b(envelopes?|activations?|obligations?|attention items?)\b|ENV-|STP-|ATT-`)

type testingT interface {
	Helper()
	Fatalf(string, ...any)
}

// AssertNoKernelWords fails the test if output names a kernel noun or ID.
func AssertNoKernelWords(t testingT, output string) {
	t.Helper()
	if found := kernelWords.FindAllString(output, -1); len(found) > 0 {
		t.Fatalf("human output names kernel words %q:\n%s", found, output)
	}
}

// AssertNoOperationNames fails if output contains one of the supplied operation
// identifiers. Callers supply the live command tree's names, rather than a
// second inventory that could miss a new command.
func AssertNoOperationNames(t testingT, output string, operations ...string) {
	t.Helper()
	names := make(map[string]bool, len(operations))
	for _, operation := range operations {
		names[operation] = true
	}
	for _, token := range operationTokens.FindAllString(output, -1) {
		if names[token] {
			t.Fatalf("human output names operations %q:\n%s", token, output)
			return
		}
	}
}

var operationTokens = regexp.MustCompile(`[[:alnum:]_-]+(?:\.[[:alnum:]_-]+)+`)
