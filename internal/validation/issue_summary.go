package validation

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const issueSummaryLimit = 500

// NormalizeIssueSummary validates a single paragraph and trims its outer whitespace.
func NormalizeIssueSummary(value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("summary must be valid UTF-8")
	}
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("summary is required when supplied")
	}
	if utf8.RuneCountInString(trimmed) > issueSummaryLimit {
		return "", fmt.Errorf("summary exceeds %d characters", issueSummaryLimit)
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("summary contains a control character")
		}
		if r == '\u2028' || r == '\u2029' {
			return "", fmt.Errorf("summary contains a line break")
		}
	}
	return trimmed, nil
}
