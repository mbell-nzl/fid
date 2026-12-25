package display

import (
	"slices"
	"strings"
	"testing"
)

func TestReferenceRowsWrapWholeTitles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, title, right string
		width              int
		want               []string
	}{
		{"short", "Short", "done", 27, []string{"  ○ FID-a  Short       done"}},
		{"ten columns beside state", "Alpha beta gamma delta", "done", 27,
			[]string{"  ○ FID-a  Alpha beta  done", "           gamma delta"}},
		{"nine columns moves state below", "Alpha beta gamma delta", "done", 26,
			[]string{"  ○ FID-a  Alpha beta", "           gamma delta", "                      done"}},
		{"long word uses the full continuation", "abcdefghijklmnopq", "done", 27,
			[]string{"  ○ FID-a  abcdefghij  done", "           klmnopq"}},
		{"word moves before it breaks", "Alpha abcdefghijklmnopq end", "done", 27,
			[]string{"  ○ FID-a  Alpha       done", "           abcdefghijklmnop", "           q end"}},
		{"spaces within a line", "Alpha  bet gamma delta", "", 22,
			[]string{"  ○ FID-a  Alpha  bet", "           gamma delta"}},
		{"wide characters count as runes", "你好世界🚀你好世界🚀你好", "done", 27,
			[]string{"  ○ FID-a  你好世界🚀你好世界🚀  done", "           你好"}},
		{"escape crosses the column", "abcdefg\x1bhij", "done", 27,
			[]string{"  ○ FID-a  abcdefg     done", "           " + `\u001bhij`}},
		{"literal escape crosses the column", `abcdefg\u001bhij`, "done", 27,
			[]string{"  ○ FID-a  abcdefg     done", "           " + `\u001bhij`}},
		{"escape wider than the column", "abc\U000e0001xyz", "", 17,
			[]string{"  ○ FID-a  abc", "           " + `\U000e0001`, "           xyz"}},
		{"control after a backslash", "abc\\\x1bxyz", "", 17,
			[]string{"  ○ FID-a  abc\\", "           " + `\u001b`, "           xyz"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			row := ReferenceRow{Prefix: "  ", Symbol: SymbolUnstarted, ID: "FID-a", Title: tc.title, Right: tc.right, Width: tc.width, IDWidth: 5}
			if got := (Renderer{}).ReferenceRow(row); !slices.Equal(got, tc.want) {
				t.Fatalf("reference = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNestedTaskReferenceWrapsBeforeItsBlocker(t *testing.T) {
	t.Parallel()
	const id, blocker = "ABCDEFGHIJKLMNOP-a00001", "ABCDEFGHIJKLMNOP-b00001"
	lane := "assured"
	strip := strings.NewReplacer("\033[0m", "", "\033[33m", "", "\033[36m", "")
	for _, tc := range []struct {
		name, title          string
		first, second, third string
	}{
		{"words", "Read every word", "Read", "every", "word"},
		{"escape overflows six title columns", "abc\U000e0001xyz", "abc", `\U000e0001`, "xyz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			row := ReferenceRow{Prefix: "      ", Symbol: SymbolUnstarted, ID: id, Title: tc.title,
				Right: "blocked by " + blocker, RightRole: RoleWarning, Width: 51, IDWidth: len(id)}
			want := []string{
				"      ○ " + id + "  [ASSURED]   " + tc.first,
				strings.Repeat(" ", 45) + tc.second,
				strings.Repeat(" ", 45) + tc.third,
				strings.Repeat(" ", 17) + "blocked by " + blocker,
			}
			for _, renderer := range []Renderer{{}, {Color: true}} {
				got := renderer.TaskReferenceRow(row, &lane)
				for i := range got {
					got[i] = strip.Replace(got[i])
				}
				if !slices.Equal(got, want) {
					t.Fatalf("colour=%v: nested reference = %q, want %q", renderer.Color, got, want)
				}
			}
		})
	}
}
