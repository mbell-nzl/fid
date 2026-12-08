package display

import (
	"slices"
	"testing"
)

func TestWrapKeepsLiteralPathsWhole(t *testing.T) {
	t.Parallel()
	path := "/tmp/work tree"
	for _, tc := range []struct {
		name, text string
		width      int
		keep, want []string
	}{
		{"fits", "fix " + path, 30, []string{path}, []string{"fix " + path}},
		{"moves to next line", "fix " + path + " now", 16, []string{path}, []string{"fix", path, "now"}},
		{"past the edge with punctuation", "fix " + path + ", then retry", 10, []string{path}, []string{"fix", path + ",", "then retry"}},
		{"two paths", path + " and docs/a b.md", 16, []string{path, "docs/a b.md"}, []string{path, "and docs/a b.md"}},
		{"longest matching path", path + " two and " + path, 14, []string{path, path + " two"}, []string{path + " two", "and", path}},
		{"reversed prefix order", path + " two and " + path, 14, []string{path + " two", path}, []string{path + " two", "and", path}},
		{"repeated spaces", "fix /tmp/a  b now", 10, []string{"/tmp/a  b"}, []string{"fix", "/tmp/a  b", "now"}},
		{"leading and trailing spaces", "fix  /tmp/a b  now", 10, []string{" /tmp/a b "}, []string{"fix", " /tmp/a b ", "now"}},
		{"escaped controls", `fix /tmp/a\t b now`, 12, []string{`/tmp/a\t b`}, []string{"fix", `/tmp/a\t b`, "now"}},
		{"prose stays prose", "fix a/b c/d now", 9, nil, []string{"fix a/b", "c/d now"}},
		{"empty and absent literals", "one two three", 7, []string{"", "missing path"}, []string{"one two", "three"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			keep := slices.Clone(tc.keep)
			if got := Wrap(tc.text, tc.width, tc.width, keep...); !slices.Equal(got, tc.want) {
				t.Fatalf("Wrap(%q) = %q, want %q", tc.text, got, tc.want)
			}
			if !slices.Equal(keep, tc.keep) {
				t.Fatalf("Wrap changed its caller's literals: %q", keep)
			}
		})
	}
}
