package epicrecord

import "strings"

// TaskTarget binds task work to a particular pre-approved run and its branch.
// Ordinary task receipts omit it and continue to use the project's default.
type TaskTarget struct {
	RunID  string `json:"run_id"`
	Branch string `json:"branch"`
}

func (t TaskTarget) Valid() bool {
	return strings.TrimSpace(t.RunID) != "" && strings.HasPrefix(t.Branch, "epic/") && len(t.Branch) > len("epic/")
}

// Equal also compares ordinary work, which has no recorded run target.
func (t *TaskTarget) Equal(other *TaskTarget) bool {
	if t == nil || other == nil {
		return t == other
	}
	return *t == *other
}
