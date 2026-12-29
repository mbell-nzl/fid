package status

// CICandidate identifies an unmerged hand-off whose CI the loop may observe.
// The required names come from the current trusted default-branch policy.
// The recorder still checks the task's state, reservation and exact hand-off.
type CICandidate struct {
	TaskID         string   `json:"task_id"`
	EpicID         *string  `json:"epic_id"`
	HandoffID      string   `json:"handoff_id"`
	Head           string   `json:"head"`
	PR             string   `json:"pr"`
	RequiredChecks []string `json:"required_checks"`
}
