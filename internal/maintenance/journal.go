package maintenance

import (
	"fmt"
	"io/fs"

	"github.com/mbell-nzl/fid/internal/journal"
)

// CheckJournal validates before the command opens or refreshes its installed
// projection. A failed journal audit skips all projection checks, including info.
func CheckJournal(journalDir string, migrationsFS fs.FS) (Result, error) {
	findings, err := journal.ValidateJournal(journalDir, migrationsFS)
	if err != nil {
		return Result{}, err
	}
	result := Result{Errors: make([]Finding, 0, len(findings)), Warnings: make([]Finding, 0)}
	for _, finding := range findings {
		result.Errors = append(result.Errors, Finding{
			Check: "journal", EntityID: fmt.Sprintf("%s:%d", finding.File, finding.Line), Message: finding.Err.Error(),
		})
	}
	if len(findings) > 0 {
		result.Warnings = append(result.Warnings, Finding{Check: "journal", EntityID: journalDir, Message: "projection checks were skipped because journal validation failed"})
	}
	return result, nil
}
