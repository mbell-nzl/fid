package checkrecord

import "strings"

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
