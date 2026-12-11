package checkrecord

import (
	"strings"
	"testing"
)

func TestReceiptLastOutputLine(t *testing.T) {
	t.Parallel()
	marker := "\n... 9999 bytes omitted ...\n"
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
		{"normalized head", "FAIL package" + blanks[:len(blanks)-len("FAIL package")-2] + marker + blanks, "FAIL package", 20000},
		{"historical head only", "FAIL package\n" + blanks, "FAIL package", 20000},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			result := Result{OutputExcerpt: row.excerpt, OutputBytes: row.bytes}
			if got := result.LastOutputLine(); got != row.want {
				t.Fatalf("last line=%q, want %q", got, row.want)
			}
		})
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
