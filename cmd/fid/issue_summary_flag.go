package main

import "github.com/mbell-nzl/fid/internal/validation"

// issueSummaryFlag reports the violated text rule during flag parsing and
// retains the supplied value for the issue command's request digest.
type issueSummaryFlag string

func (value *issueSummaryFlag) Set(raw string) error {
	if _, err := validation.NormalizeIssueSummary(raw); err != nil {
		return err
	}
	*value = issueSummaryFlag(raw)
	return nil
}

func (value *issueSummaryFlag) String() string { return string(*value) }
func (value *issueSummaryFlag) Type() string   { return "string" }
