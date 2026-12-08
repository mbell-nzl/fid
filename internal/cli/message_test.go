package cli

import (
	"strings"
	"testing"
)

func TestEscapeControlTextIncludesFormatCharacters(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, input, want string }{
		{"bidi override", "a\u202eb", `a\u202eb`},
		{"direction isolate", "a\u2066b", `a\u2066b`},
		{"zero width joiner", "a\u200db", `a\u200db`},
		{"supplementary format", "a\U000e0001b", `a\U000e0001b`},
		{"ordinary Unicode", "café e\u0301 界", "café e\u0301 界"},
		{"literal escapes", `\u202e\U000e0001`, `\u202e\U000e0001`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := EscapeControlText(test.input); got != test.want {
				t.Fatalf("EscapeControlText() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestBoundedMessage(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ name, input, want string }{
		{"controls", "a\n\r\t\x1b\x7f\u0085b", `a\n\r\t\u001b\u007f\u0085b`},
		{"formats", "a\u202e\U000e0001b", `a\u202e\U000e0001b`},
		{"512", strings.Repeat("a", 512), strings.Repeat("a", 512)},
		{"513", strings.Repeat("a", 513), strings.Repeat("a", 511) + "…"},
		{"scalars", strings.Repeat("界", 513), strings.Repeat("界", 511) + "…"},
		{"escaped 512", strings.Repeat("a", 506) + "\x1b", strings.Repeat("a", 506) + `\u001b`},
		{"escaped 513", "\x1b" + strings.Repeat("a", 507), `\u001b` + strings.Repeat("a", 505) + "…"},
		{"escape cut", strings.Repeat("a", 509) + "\x1bmore", strings.Repeat("a", 509) + "…"},
		{"supplementary format cut", strings.Repeat("a", 507) + "\U000e0001more", strings.Repeat("a", 507) + "…"},
		{"already escaped", `\x1b\n\t\u0085\U0001f600\\`, `\x1b\n\t\u0085\U0001f600\\`},
		{"quoted cut", strings.Repeat("a", 509) + `\x1bmore`, strings.Repeat("a", 509) + "…"},
		{"backslash pair cut", strings.Repeat("a", 510) + `\\tail`, strings.Repeat("a", 510) + "…"},
		{"Unicode escape cut", strings.Repeat("a", 507) + `\U0001f600tail`, strings.Repeat("a", 507) + "…"},
		{"octal escape cut", strings.Repeat("a", 510) + `\033tail`, strings.Repeat("a", 510) + "…"},
		{"literal slash", strings.Repeat("a", 509) + `\users!`, strings.Repeat("a", 509) + `\u` + "…"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := BoundedMessage(row.input); got != row.want {
				t.Fatalf("message = %q, want %q", got, row.want)
			}
		})
	}
}

// Escaped text cut to a column drops an escape that crosses the cut whole,
// as BoundedMessage does, so no escape is left half shown.
func TestCutEscapedText(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, input string
		width       int
		want        string
	}{
		{"fits", "short", 10, "short"},
		{"exactly fits", "abcde", 5, "abcde"},
		{"cut", "abcdefgh", 5, "abcd…"},
		{"scalars", "界界界界界界", 4, "界界界…"},
		{"escape crosses the cut", `ab\u001bcd`, 5, "ab…"},
		{"escape before the cut", `\nabcdef`, 5, `\nab…`},
		{"escape ends at the cut", `ab\u001bcd`, 9, `ab\u001b…`},
		{"one column", "abc", 1, "…"},
		{"no columns", "abc", 0, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if got := CutEscapedText(row.input, row.width); got != row.want {
				t.Fatalf("CutEscapedText(%q, %d) = %q, want %q", row.input, row.width, got, row.want)
			}
		})
	}
}
