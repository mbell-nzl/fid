package export

import (
	"crypto/sha256"
	"fmt"
	"hash"
)

// journalValidationState validates a complete archive or continues from an
// independently verified prefix. The digest covers Event bytes in order,
// with each line terminated by LF, regardless of archive chunk boundaries.
type journalValidationState struct {
	tracker     *journalTracker
	semantic    *semanticValidator
	hash        hash.Hash
	count       int
	terminal    string
	genesis     string
	prefixCount int
	prefixHash  string
}

func newJournalValidationState() *journalValidationState {
	return &journalValidationState{tracker: newJournalTracker(), hash: sha256.New()}
}

func (state *journalValidationState) digest() string {
	return fmt.Sprintf("sha256:%x", state.hash.Sum(nil))
}

func (state *journalValidationState) accept(line []byte) error {
	state.count++
	if state.count == 1 {
		state.genesis = digest(line)
	}
	_, _ = state.hash.Write(line)
	_, _ = state.hash.Write([]byte{'\n'})
	if state.count <= state.prefixCount {
		if state.count == state.prefixCount && state.digest() != state.prefixHash {
			return fmt.Errorf("backup validation prefix changed")
		}
		return nil
	}
	terminal, err := validateJournalLine(line, state.tracker)
	if err != nil {
		return err
	}
	state.terminal = terminal
	if state.semantic != nil {
		return state.semantic.accept(line)
	}
	return nil
}
