package policy

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestRequiredGitHubChecksPolicy(t *testing.T) {
	t.Parallel()
	decode := func(text string) Effective {
		t.Helper()
		f, err := config.DecodeProject([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return Resolve(f)
	}
	first := decode("[merge]\nrequired_github_checks=['tests', 'quality', 'tests']")
	same := decode("[merge]\nrequired_github_checks=['quality', 'tests']")
	empty := decode("")
	if first.Digest() != same.Digest() || first.Digest() == empty.Digest() {
		t.Fatal("required GitHub checks are not canonical or not digested")
	}
	raw, err := first.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	var replayed Effective
	if err := json.Unmarshal(raw, &replayed); err != nil {
		t.Fatal(err)
	}
	if err := replayed.ValidateRecorded(); err != nil || replayed.Digest() != first.Digest() {
		t.Fatalf("snapshot lost GitHub checks: %s, %v", raw, err)
	}
	old, err := empty.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(old, []byte("required_github_checks")) {
		t.Fatal("unset list changed historical snapshot encoding")
	}
	var invalid map[string]any
	if err := json.Unmarshal(raw, &invalid); err != nil {
		t.Fatal(err)
	}
	invalid["required_github_checks"] = []string{""}
	bad, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bad, &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.ValidateRecorded() == nil {
		t.Fatal("recorded policy admitted a blank GitHub check name")
	}
}
