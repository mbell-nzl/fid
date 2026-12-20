package policy

import (
	"encoding/json"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestSeparateReviewDigestAndHistoricalDefault(t *testing.T) {
	t.Parallel()
	policies := map[string]Effective{}
	for _, tc := range []struct{ name, text string }{
		{"default", ""},
		{"on", "[lanes.assured]\nseparate_review = true"},
		{"off", "[lanes.assured]\nseparate_review = false"},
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
		if err := replayed.ValidateRecorded(); err != nil {
			t.Fatal(err)
		}
		if replayed.Digest() != p.Digest() || replayed.Lanes["assured"].SeparateReviewRequired() != (tc.name != "off") {
			t.Fatalf("round trip lost review policy: %s", raw)
		}
		policies[tc.name] = p
	}
	if policies["default"].Digest() != policies["on"].Digest() || policies["default"].Digest() == policies["off"].Digest() {
		t.Fatal("review policy digests do not match effective requirements")
	}
	// Historical snapshots omit the new field: their canonical bytes and
	// digests remain unchanged, and they keep the separate review requirement.
	raw, err := policies["default"].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	var historical map[string]any
	if err := json.Unmarshal(raw, &historical); err != nil {
		t.Fatal(err)
	}
	for _, lane := range historical["lanes"].(map[string]any) {
		if _, exists := lane.(map[string]any)["separate_review"]; exists {
			t.Fatal("default changed historical policy encoding")
		}
	}
}
