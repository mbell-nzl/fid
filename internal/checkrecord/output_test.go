package checkrecord

import (
	"fmt"
	"strings"
	"testing"
)

func TestReceiptLastOutputLine(t *testing.T) {
	t.Parallel()
	digest := BytesDigest([]byte("child output"))
	marker := "\n... 9999 bytes omitted, output " + digest + " ...\n"
	blanks := strings.Repeat("\n", 2<<10)
	for _, row := range []struct {
		name, excerpt, want string
		bytes               int64
	}{
		{"blank tail", "FAIL package\n" + blanks[:len(blanks)-len("FAIL package\n")] + marker + blanks, "FAIL package", 20000},
		{"all blank", blanks + marker + blanks, "", 20000},
		{"real marker short", "... 99 bytes omitted ...\n", "... 99 bytes omitted ...", 25},
		{"real marker tail", blanks + marker + "... 99 bytes omitted ...\n", "... 99 bytes omitted ...", 20000},
		{"real marker head", "... 99 bytes omitted ...\n" + blanks[25:] + marker + blanks, "... 99 bytes omitted ...", 20000},
		{"adjacent real marker head", blanks[:2024] + "\n... 9 bytes omitted ..." + marker + blanks, "... 9 bytes omitted ...", 22048},
		{"normalized head", "FAIL package" + blanks[:len(blanks)-len("FAIL package")-2] + marker + blanks, "FAIL package", 20000},
		{"historical head only", "FAIL package\n" + blanks, "FAIL package", 20000},
		{"historical omission marker", "FAIL package\n... 9999 bytes omitted ...\n" + blanks, "... 9999 bytes omitted ...", 20000},
		{"wrong digest", blanks + "\n... 99 bytes omitted, output " + BytesDigest(nil) + " ...\n", "... 99 bytes omitted, output " + BytesDigest(nil) + " ...", 20000},
		{"historical marker suffix", "\n... 99 bytes omitted ...child\n", "... 99 bytes omitted ...child", 20000},
		{"historical marker no newline", "\n... 99 bytes omitted ...", "... 99 bytes omitted ...", 20000},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			result := Result{OutputExcerpt: row.excerpt, OutputBytes: row.bytes, OutputDigest: digest}
			if got := result.LastOutputLine(); got != row.want {
				t.Fatalf("last line=%q, want %q", got, row.want)
			}
		})
	}
}

func TestReceiptLastOutputLineContractedHead(t *testing.T) {
	t.Parallel()
	digest := BytesDigest([]byte("child output"))
	marker := "\n... 9999 bytes omitted, output " + digest + " ...\n"
	childMarker := "... 7 bytes omitted ..."
	wrongDigestMarker := "... 9 bytes omitted, output " + BytesDigest(nil) + " ..."
	for _, size := range []int{0, 1, 3, 2045} {
		for _, childLine := range []string{childMarker, wrongDigestMarker} {
			t.Run(fmt.Sprintf("%d/%s", size, childLine), func(t *testing.T) {
				t.Parallel()
				result := Result{
					OutputBytes: 30000, OutputDigest: digest,
					OutputExcerpt: strings.Repeat("\n", size) + marker + childLine + strings.Repeat("\n", 13000),
				}
				if got := result.LastOutputLine(); got != childLine {
					t.Fatalf("last line=%q, want %q", got, childLine)
				}
			})
		}
	}
}

func TestLastOutputLine(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ name, output, want string }{
		{"empty", "", ""},
		{"blank", "\n \t\r\n\u2003\n", ""},
		{"no newline", "FAIL package", "FAIL package"},
		{"trailing blanks", "ok first\nFAIL package\n\n \t\n", "FAIL package"},
		{"CRLF", "ok first\r\nFAIL package\r\n\r\n", "FAIL package"},
		{"preserve content", "first\n  failure \x1b[31m \n", "  failure \x1b[31m "},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if got := LastOutputLine(row.output); got != row.want {
				t.Fatalf("last line=%q, want %q", got, row.want)
			}
		})
	}
}
