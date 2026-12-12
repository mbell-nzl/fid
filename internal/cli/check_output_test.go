package cli

import "testing"

func TestCheckFailureOutputDetails(t *testing.T) {
	t.Parallel()
	for _, code := range []Code{CodeCheckUnsuccessful, CodeCheckNotQualified} {
		t.Run(string(code), func(t *testing.T) {
			t.Parallel()
			for _, row := range []struct {
				name  string
				check any
				valid bool
			}{
				{"line", map[string]any{"id": "CHK-123456", "name": "test", "outcome": "failed", "last_output_line": "FAIL"}, true},
				{"empty line", map[string]any{"id": "CHK-123456", "name": "test", "outcome": "passed", "last_output_line": ""}, true},
				{"missing line", map[string]any{"id": "CHK-123456", "name": "test", "outcome": "failed"}, false},
				{"wrong type", map[string]any{"id": "CHK-123456", "name": "test", "outcome": "failed", "last_output_line": 3}, false},
				{"extra field", map[string]any{"id": "CHK-123456", "name": "test", "outcome": "failed", "last_output_line": "FAIL", "unexpected": "extra"}, false},
				{"not an object", "FAIL", false},
			} {
				t.Run(row.name, func(t *testing.T) {
					t.Parallel()
					details := map[string]any{"check_ids": []string{"CHK-123456"}, "checks": []any{row.check}}
					if code == CodeCheckUnsuccessful {
						details["outcomes"] = []string{"failed"}
					} else {
						details["reasons"] = []string{"tree-dirty"}
					}
					_, err := NewFailure(code, "check failed", &Subject{Type: SubjectIssue, ID: "FID-123456"}, details)
					if (err == nil) != row.valid {
						t.Fatalf("valid=%v, error=%v", row.valid, err)
					}
				})
			}
		})
	}
}
