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

func TestMaxBehindUpdatesConfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text string
		want       int64
	}{
		{"absent", "", 3},
		{"explicit", "[merge]\nmax_behind_updates=2", 2},
		{"zero", "[merge]\nmax_behind_updates=0", 0},
		{"negative", "[merge]\nmax_behind_updates=-1", 0},
		{"fraction", "[merge]\nmax_behind_updates=1.5", 0},
		{"string", "[merge]\nmax_behind_updates='3'", 0},
		{"case", "[merge]\nMax_Behind_Updates=3", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file, err := DecodeProject([]byte(tc.text))
			if tc.want == 0 {
				if err == nil {
					t.Fatal("invalid update cap accepted")
				}
				return
			}
			if err != nil || file.MaxBehindUpdates != tc.want {
				t.Fatalf("cap=%d err=%v", file.MaxBehindUpdates, err)
			}
		})
	}
}
