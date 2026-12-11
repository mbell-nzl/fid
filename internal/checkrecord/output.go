package checkrecord

import (
	"regexp"
	"strings"
)

// Leave the trailing newline available to start an adjacent marker-shaped line.
var outputOmissionMarker = regexp.MustCompile(`\n\.\.\. [0-9]+ bytes omitted \.\.\.`)

// LastOutputLine excludes the inserted omission marker from retained output.
// Historical receipts without that marker are still read as plain excerpts.
func (result Result) LastOutputLine() string {
	excerpt := result.OutputExcerpt
	if result.OutputBytes > ExcerptLimit {
		var marker []int
		for _, candidate := range outputOmissionMarker.FindAllStringIndex(excerpt, -1) {
			if candidate[0] > 2<<10 {
				break
			}
			if candidate[1] >= len(excerpt) || excerpt[candidate[1]] != '\n' {
				continue
			}
			candidate[1]++
			marker = candidate
		}
		if marker != nil {
			if line := LastOutputLine(excerpt[marker[1]:]); line != "" {
				return line
			}
			return LastOutputLine(excerpt[:marker[0]])
		}
	}
	return LastOutputLine(excerpt)
}

// LastOutputLine returns the last non-blank line of the retained output.
// Preserve whitespace on that line, apart from a CR in a CRLF line ending.
func LastOutputLine(excerpt string) string {
	for excerpt != "" {
		index := strings.LastIndexByte(excerpt, '\n')
		line := strings.TrimSuffix(excerpt[index+1:], "\r")
		if strings.TrimSpace(line) != "" {
			return line
		}
		if index < 0 {
			break
		}
		excerpt = excerpt[:index]
	}
	return ""
}
