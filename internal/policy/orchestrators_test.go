package policy

import (
	"bytes"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestOrchestratorEffectivePolicy(t *testing.T) {
	t.Parallel()
	decode := func(text string) Effective {
		t.Helper()
		f, err := config.DecodeProject([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return Resolve(f)
	}
	first := decode("[actors]\norchestrators=['agent:b','agent:a','agent:b']")
	same := decode("[actors]\norchestrators=['agent:a','agent:b']")
	empty := decode("")
	if first.Digest() != same.Digest() || first.Digest() == empty.Digest() {
		t.Fatal("orchestrator membership not canonical or not digested")
	}
	if len(first.Orchestrators) != 2 || first.Orchestrators[0] != "agent:a" {
		t.Fatal(first.Orchestrators)
	}
	old, err := empty.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(old, []byte("orchestrators")) {
		t.Fatal("empty actor list changes historical canonical payloads")
	}
	first.Orchestrators = []string{"human:mark"}
	if first.ValidateRecorded() == nil {
		t.Fatal("recorded policy admitted a human orchestrator")
	}
}
