package checkrecord

import (
	"regexp"
	"strings"
)

// LastOutputLine excludes the inserted omission marker from retained output.
// Receipts without a digest-bearing marker are read as plain excerpts.
func (result Result) LastOutputLine() string {
	excerpt := result.OutputExcerpt
	if result.OutputBytes > ExcerptLimit && result.OutputDigest != "" {
		// Match the receipt's digest, regardless of how normalization shortened
		// the head. Marker-shaped child lines with other digests remain output.
		// Beyond OutputLimit the digest covers only captured bytes, so a
		// deliberately constructed child line could match it.
		pattern := `\n\.\.\. [0-9]+ bytes omitted, output ` + regexp.QuoteMeta(result.OutputDigest) + ` \.\.\.\n`
		marker := regexp.MustCompile(pattern).FindStringIndex(excerpt)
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
