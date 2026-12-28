package epicplan

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// ApprovedBrief belongs to the first start receipt. An empty path records
// that the task had no linked brief when it started.
type ApprovedBrief struct {
	ApprovalID string `json:"approval_id"`
	Commit     string `json:"commit,omitempty"`
	Path       string `json:"path,omitempty"`
	Digest     string `json:"digest,omitempty"`
	Missing    bool   `json:"missing,omitempty"`
}

func (b ApprovedBrief) Valid() bool {
	if b.ApprovalID == "" {
		return false
	}
	if b.Path == "" {
		return b.Digest == "" && !b.Missing && (b.Commit == "" || validHex(b.Commit, 40) || validHex(b.Commit, 64))
	}
	return (validHex(b.Commit, 40) || validHex(b.Commit, 64)) &&
		(Document{Path: b.Path, Digest: b.Digest, Missing: b.Missing}).valid()
}

// BriefForStart selects the task's linked brief from the current approval.
// A discovered blocker may use a path already included in that approval.
func BriefForStart(q Queryer, task string, a Approval) (*ApprovedBrief, error) {
	if a.Binding.Snapshot == nil {
		return nil, nil
	}
	docs := a.Binding.Snapshot.Documents
	b := &ApprovedBrief{ApprovalID: a.ID}
	if docs != nil {
		b.Commit = docs.Commit
	}
	var file sql.NullString
	if err := q.QueryRow(`SELECT spec_md_path FROM issues WHERE id=?`, task).Scan(&file); err != nil {
		return nil, err
	}
	if !file.Valid {
		return b, nil
	}
	if docs == nil {
		return nil, fmt.Errorf("approval %s does not bind brief %s", a.ID, file.String)
	}
	for _, d := range docs.Files {
		if d.Path == file.String {
			b.Path, b.Digest, b.Missing = d.Path, d.Digest, d.Missing
			return b, nil
		}
	}
	return nil, fmt.Errorf("brief %s for %s is absent from its approval %s", file.String, task, a.ID)
}

// StartedBrief reads the canonical start receipt. Resuming or approving a
// newer plan never replaces it. Historical starts have no such binding.
func StartedBrief(q Queryer, task string) (*ApprovedBrief, error) {
	var raw string
	err := q.QueryRow(`SELECT result_json FROM idempotency_results
 WHERE result_entity_id=? AND operation_scope LIKE 'task.start:%' ORDER BY aggregate_sequence LIMIT 1`, task).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Admission decodes the envelope as a struct, whose field names match
	// case-insensitively. Decode it the same way instead of using a JSON path.
	var stored struct {
		Fields map[string]json.RawMessage `json:"fields"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return nil, fmt.Errorf("read start receipt: %w", err)
	}
	value, ok := stored.Fields["approved_brief"]
	if !ok {
		return nil, nil
	}
	var b ApprovedBrief
	if err := json.Unmarshal(value, &b); err != nil {
		return nil, fmt.Errorf("read started brief: %w", err)
	}
	if !b.Valid() {
		return nil, fmt.Errorf("invalid approved brief for %s", task)
	}
	return &b, nil
}
