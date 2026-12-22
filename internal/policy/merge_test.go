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

func TestBehindUpdatePolicySnapshots(t *testing.T) {
	t.Parallel()
	policies := map[string]Effective{}
	for _, tc := range []struct {
		name, text string
		cap        int64
	}{
		{"default", "", 3},
		{"explicit default", "[merge]\nmax_behind_updates=3", 3},
		{"custom", "[merge]\nmax_behind_updates=7", 7},
	} {
		file, err := config.DecodeProject([]byte(tc.text))
		if err != nil {
			t.Fatal(err)
		}
		p := Resolve(file)
		raw, err := p.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		var replayed Effective
		if err := json.Unmarshal(raw, &replayed); err != nil {
			t.Fatal(err)
		}
		if err := replayed.ValidateRecorded(); err != nil || replayed.Digest() != p.Digest() || replayed.BehindUpdateCap() != tc.cap {
			t.Fatalf("policy round trip: %s %v", raw, err)
		}
		policies[tc.name] = p
	}
	if policies["default"].Digest() != policies["explicit default"].Digest() || policies["custom"].Digest() == policies["default"].Digest() {
		t.Fatal("cap not canonically digested")
	}
	raw, err := policies["default"].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("max_behind_updates")) {
		t.Fatal("default changed historical snapshot bytes")
	}
	invalid := policies["custom"]
	invalid.MaxBehindUpdates = -1
	if invalid.ValidateRecorded() == nil {
		t.Fatal("negative cap admitted on replay")
	}
}
