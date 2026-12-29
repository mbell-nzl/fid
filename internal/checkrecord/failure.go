package checkrecord

import (
	"fmt"
	"slices"
	"strings"
)

// RepositoryChanged refuses a check whose observation could not settle. The
// code and reason also identify the loop's single fresh-key retry.
func RepositoryChanged(detail string) *Refusal {
	return &Refusal{Code: "repository-unavailable", Message: "repository observation is unsafe: changed-during-capture",
		Details: map[string]any{"reason": "changed-during-capture", "detail": detail}}
}

// RepositoryChangeDetail accepts only the recorded capture refusal shape.
// The detail is an observation of the failed capture, not derivable on replay.
func (refusal *Refusal) RepositoryChangeDetail() string {
	if refusal == nil {
		return ""
	}
	detail, _ := refusal.Details["detail"].(string)
	if detail != "" && Digest(refusal) == Digest(RepositoryChanged(detail)) {
		return detail
	}
	return ""
}

func FailureFor(response Response, captureDetail string) *Refusal {
	if len(response.Checks) != 0 && slices.Contains(response.Checks[len(response.Checks)-1].Reasons, "tree-unavailable") {
		return RepositoryChanged(captureDetail)
	}
	ids, outcomes, names, reasons := []string{}, []string{}, []string{}, []string{}
	for _, check := range response.Checks {
		if check.Outcome != "passed" {
			ids = append(ids, check.ID)
			outcomes = append(outcomes, check.Outcome)
			names = append(names, check.Name)
		}
	}
	if len(ids) > 0 {
		return &Refusal{Code: "check-unsuccessful", TaskID: response.TaskID, Message: fmt.Sprintf("%d of %d checks failed: %s", len(ids), len(response.Checks), strings.Join(names, ", ")), Details: map[string]any{"check_ids": ids, "outcomes": outcomes}}
	}
	for _, check := range response.Checks {
		if !check.Counts {
			ids = append(ids, check.ID)
			reasons = append(reasons, check.Reasons...)
		}
	}
	if len(ids) > 0 {
		return &Refusal{Code: "check-not-qualified", TaskID: response.TaskID, Message: "checks passed, but some don't count for hand-off", Details: map[string]any{"check_ids": ids, "reasons": reasons}}
	}
	return nil
}
