package waiverwork

import (
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestWaiverPreviewBox(t *testing.T) {
	t.Parallel()
	for _, populated := range []bool{false, true} {
		t.Run(map[bool]string{false: "no floors", true: "floors and paths"}[populated], func(t *testing.T) {
			t.Parallel()
			p := Preview{TaskID: "FID-123abc", Lane: "standard", Handoff: handoffrecord.Record{Lane: "assured"}}
			want := []string{"Waive FID-123abc · Assured → Standard", "Floor: none", "Hard floor: none", "paths: none", "New lane: Standard"}
			if populated {
				floor, hard := "assured", "standard"
				p.Floor = policy.Floor{Lane: &floor, HardFloor: &hard, Paths: []string{"docs/a directory with spaces/a long policy filename.md", "secure/escape\x1b.go"}, HardPaths: []string{strings.Repeat("long-", 20) + "path with spaces.go"}}
				want = []string{"Floor: Assured", "Hard floor: Standard", p.Floor.Paths[0], "secure/escape\\u001b.go", p.Floor.HardPaths[0], "New lane: Standard"}
			}
			var out strings.Builder
			if err := WritePrompt(&out, p); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if !strings.HasPrefix(got, "╭") || !strings.HasSuffix(got, display.BottomBorder(72)+"\nType FID-123abc to waive: ") || strings.ContainsRune(got, '\x1b') {
				t.Fatalf("unboxed, coloured or misplaced prompt: %q", got)
			}
			flat := strings.Join(strings.Fields(got), " ")
			for _, path := range slices.Concat(p.Floor.Paths, p.Floor.HardPaths) {
				if !strings.ContainsRune(path, '\x1b') && !strings.Contains(got, path) {
					t.Errorf("floor path split across lines: %q", path)
				}
			}
			for _, value := range want {
				if !strings.Contains(flat, value) {
					t.Errorf("preview lost %q: %s", value, got)
				}
			}
			for _, line := range strings.Split(got, "\n") {
				if display.VisibleWidth(line) > 72 && (len(p.Floor.HardPaths) == 0 || strings.TrimSpace(line) != p.Floor.HardPaths[0]) {
					t.Errorf("line exceeds width: %q", line)
				}
			}
		})
	}
}
