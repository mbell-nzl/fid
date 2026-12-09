package show

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestUsageTextTokenCounts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		count int64
		want  string
	}{
		{"zero", 0, "0"},
		{"small", 42, "42"},
		{"below thousand", 999, "999"},
		{"thousand", 1000, "1.00k"},
		{"round half up", 1005, "1.01k"},
		{"two integer digits", 15752, "15.8k"},
		{"round to ten", 9995, "10.0k"},
		{"round to hundred", 99950, "100k"},
		{"thousands", 791204, "791k"},
		{"below million carry", 999499, "999k"},
		{"million carry", 999500, "1.00M"},
		{"millions", 45184343, "45.2M"},
		{"giga", 1234567890, "1.23G"},
		{"tera", 1234567890000, "1.23T"},
		{"peta", 9007199254740993, "9.01P"},
		{"int64 maximum", math.MaxInt64, "9.22E"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := textTask()
			result.Usage = &Usage{Total: tc.count, Sessions: 2,
				ByRole: map[string]int64{"build": tc.count}, ByModel: map[string]int64{"model": tc.count}}
			for _, renderer := range []display.Renderer{{}, {Color: true}} {
				got := fidColors.Replace(writeText(t, result, renderer))
				assertRowsFitTheBox(t, got)
				want := "  Usage       " + tc.want + " tokens · 2 sessions · build " + tc.want + " · model " + tc.want + "\n"
				if !strings.Contains(got, want) {
					t.Fatalf("Usage row missing %q:\n%s", want, got)
				}
			}
			// Rendering must leave the exact integers available to JSON.
			raw, err := json.Marshal(result.Fields()["usage"])
			if err != nil {
				t.Fatal(err)
			}
			var got Usage
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Total != tc.count || got.Sessions != 2 || got.ByRole["build"] != tc.count || got.ByModel["model"] != tc.count {
				t.Fatalf("usage JSON changed: %s", raw)
			}
		})
	}
}

func TestUsageTextRoleLabels(t *testing.T) {
	t.Parallel()
	result := textTask()
	result.Usage = &Usage{Total: 12, Sessions: 1,
		ByRole:  map[string]int64{"judge.judge": 3, "review.primary": 4, "review.separate": 5},
		ByModel: map[string]int64{"judge.judge": 12, "": 0}}
	got := strings.Join(strings.Fields(writeText(t, result, display.Renderer{})), " ")
	want := "Usage 12 tokens · 1 session · judge 3 · review.primary 4 · review.separate 5 · unknown model 0 · judge.judge 12"
	if !strings.Contains(got, want) {
		t.Fatalf("Usage labels missing %q:\n%s", want, got)
	}
	raw, err := json.Marshal(result.Fields()["usage"])
	if err != nil {
		t.Fatal(err)
	}
	if want := `"by_role":{"judge.judge":3,"review.primary":4,"review.separate":5}`; !strings.Contains(string(raw), want) {
		t.Fatalf("role keys changed in JSON: %s", raw)
	}
}
