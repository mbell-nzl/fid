package display

import (
	"fmt"
	"regexp"
	"strings"
)

// Wrap breaks text at spaces into lines, the first at most first columns
// wide and the rest at most rest. Text that fits is returned as it is. A
// word wider than its line stands whole on a line of its own: fid never
// breaks inside a word, nor between a date and its time. The optional keep
// values name literal spans, such as paths with spaces, that also stay whole.
// Callers supply them in the same escaped form as text.
func Wrap(text string, first, rest int, keep ...string) []string {
	if VisibleWidth(text) <= first {
		return []string{text}
	}
	return fill(proseWords(text, keep), first, rest, "")
}

// date and clock are a date and the time after it as fid writes them,
// 2006-01-02 15:04, with any punctuation either side.
var date, clock = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}$`), regexp.MustCompile(`^[0-9]{2}:[0-9]{2}`)

// proseWords splits text at spaces, a date and its time making one word.
func proseWords(text string, keep []string) []string {
	words := []string{}
	for _, word := range splitWords(text, keep) {
		if last := len(words) - 1; last >= 0 && date.MatchString(words[last]) && clock.MatchString(word) {
			words[last] += " " + word
			continue
		}
		words = append(words, word)
	}
	return words
}

// splitWords splits only at spaces outside a known literal. Matching the
// longest literal first handles paths that share a prefix. No placeholder
// bytes are inserted into text, so any filename can be preserved verbatim.
func splitWords(text string, keep []string) []string {
	words, start := []string{}, 0
	for index := 0; index < len(text); {
		length := 0
		for _, literal := range keep {
			if len(literal) > length && strings.HasPrefix(text[index:], literal) {
				length = len(literal)
			}
		}
		if length > 0 {
			index += length
			continue
		}
		if text[index] == ' ' {
			words = append(words, text[start:index])
			start = index + 1
		}
		index++
	}
	return append(words, text[start:])
}

// WrapCommand breaks a shell command between its arguments, never between a
// flag and its value, into lines the first at most first columns wide and
// the rest at most rest. Each broken line ends in " \", so the lines run as
// one command; copying only the first leaves the shell waiting. Optional
// keep spans are escaped literals (including any shell quotes), as in Wrap.
func WrapCommand(command string, first, rest int, keep ...string) []string {
	if VisibleWidth(command) <= first {
		return []string{command}
	}
	arguments := []string{}
	words := strings.Fields(command)
	if len(keep) > 0 {
		words = splitWords(command, keep)
	}
	for _, word := range words {
		if word == "" {
			continue
		}
		if last := len(arguments) - 1; last >= 0 && isFlag(arguments[last]) && !isFlag(word) {
			arguments[last] += " " + word
			continue
		}
		arguments = append(arguments, word)
	}
	return fill(arguments, first, rest, " \\")
}

// isFlag says whether an argument is a flag still waiting for its value.
func isFlag(argument string) bool {
	return strings.HasPrefix(argument, "-") && !strings.Contains(argument, " ")
}

// fill packs words into lines, joined by spaces, ending each broken line in
// suffix, which must fit too; the last line needs none.
func fill(words []string, first, rest int, suffix string) []string {
	lines, line, width := []string{}, "", first
	end := 0
	for index, word := range words {
		room := width - VisibleWidth(suffix)
		if index == len(words)-1 {
			room = width
		}
		switch {
		case line == "":
			line = word
		case VisibleWidth(line)+1+VisibleWidth(word) <= room:
			line += " " + word
		default:
			lines = append(lines, line[:end]+suffix)
			line, width = word, rest
		}
		// Drop separator spaces at a break, preserving spaces inside a literal.
		if word != "" {
			end = len(line)
		}
	}
	return append(lines, line)
}

// StateText is how a workflow state reads: underscores as spaces, and todo
// as "to do".
func StateText(state string) string {
	if state == "in_epic" {
		return "in the epic"
	}
	if state == "todo" {
		return "to do"
	}
	return strings.ReplaceAll(state, "_", " ")
}

// BlockedText names an unstarted issue's first open blocker and how many
// more there are, or is empty when nothing blocks it.
func BlockedText(blockers []string) string {
	switch len(blockers) {
	case 0:
		return ""
	case 1:
		return "blocked by " + blockers[0]
	}
	return fmt.Sprintf("blocked by %s +%d", blockers[0], len(blockers)-1)
}
