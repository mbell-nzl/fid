package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSeparateReviewPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text       string
		wantOff, refused bool
	}{
		{"default", "", false, false},
		{"assured unset", "[lanes.assured]", false, false},
		{"assured true", "[lanes.assured]\nseparate_review = true", false, false},
		{"assured false", "[lanes.assured]\nseparate_review = false", true, false},
		{"routine false", "[lanes.routine]\nseparate_review = false", false, true},
		{"routine true", "[lanes.routine]\nseparate_review = true", false, true},
		{"standard false", "[lanes.standard]\nseparate_review = false", false, true},
		{"standard true", "[lanes.standard]\nseparate_review = true", false, true},
		{"wrong type", "[lanes.assured]\nseparate_review = 'false'", false, true},
		{"wrong case", "[lanes.assured]\nSEPARATE_REVIEW = false", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file, err := DecodeProject([]byte(tc.text))
			if tc.refused {
				if err == nil {
					t.Fatal("accepted invalid separate_review")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(file.Lanes["assured"])
			if err != nil {
				t.Fatal(err)
			}
			if off := strings.Contains(string(raw), `"separate_review":false`); off != tc.wantOff {
				t.Fatalf("lane=%s, want off=%t", raw, tc.wantOff)
			}
		})
	}
}
