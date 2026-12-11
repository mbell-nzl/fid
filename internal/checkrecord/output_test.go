package checkrecord

import "testing"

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
