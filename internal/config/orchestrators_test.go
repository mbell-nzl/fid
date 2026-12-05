package config

import "testing"

func TestOrchestratorPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text  string
		valid bool
	}{
		{`[actors]
orchestrators = ["agent:orchestrator", "agent:loop-2"]`, true},
		{`[actors]
orchestrators = []`, true},
		{`[actors]
orchestrators = ["human:mark"]`, false},
		{`[actors]
orchestrators = ["service:ci"]`, false},
		{`[actors]
orchestrators = ["agent:"]`, false},
		{`[actors]
orchestrators = ["agent:bad name"]`, false},
		{`[Actors]
orchestrators = ["agent:loop"]`, false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeProject([]byte(tc.text))
			if (err == nil) != tc.valid {
				t.Fatalf("DecodeProject() = %v, valid=%v", err, tc.valid)
			}
		})
	}
}
