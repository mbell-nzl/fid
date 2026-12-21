package config

import (
	"strings"
	"testing"
)

func TestRequiredGitHubChecksConfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value string
		valid       bool
	}{
		{"names", `['quality', 'tests (0)', 'Build / Windows']`, true},
		{"empty", `[]`, true},
		{"blank", `['']`, false},
		{"whitespace", `['  ']`, false},
		{"control", `["quality\n"]`, false},
		{"wrong type", `true`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeProject([]byte("[merge]\nrequired_github_checks = " + tc.value))
			if (err == nil) != tc.valid || err != nil && !strings.Contains(err.Error(), "required_github_checks") {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}
