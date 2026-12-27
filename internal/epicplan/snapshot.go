package epicplan

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/db"
)

// Snapshot contains the plan's requirements and scheduling, independent of the
// mutable progress and display fields of the issues.
type Snapshot struct {
	Scheduling  string        `json:"scheduling"`
	BlockedBy   []string      `json:"blocked_by"`
	Tasks       []TaskBinding `json:"tasks"`
	Validations []Validation  `json:"validations"`
	Documents   *Documents    `json:"documents,omitempty"`
}

type TaskBinding struct {
	ID        string      `json:"id"`
	Kind      string      `json:"kind"`
	ParentID  string      `json:"parent_id"`
	Lane      string      `json:"lane,omitempty"`
	Sequence  *int        `json:"sequence,omitempty"`
	Priority  *int        `json:"priority,omitempty"`
	Criteria  []Criterion `json:"criteria"`
	BlockedBy []string    `json:"blocked_by"`
	Blocks    []string    `json:"blocks"`
	// BriefPath is recorded only for blocker exceptions under a document-bound approval.
	BriefPath *string `json:"brief_path,omitempty"`
}

type Criterion struct {
	ID      string `json:"id"`
	Ordinal int    `json:"ordinal"`
	Text    string `json:"text"`
}

func (s Snapshot) Task(id string) *TaskBinding {
	for i := range s.Tasks {
		if s.Tasks[i].ID == id {
			return &s.Tasks[i]
		}
	}
	return nil
}

func FullBinding(q db.Queryer, epic string) (Binding, error) {
	list, generation, _, err := Read(q, epic)
	if err != nil {
		return Binding{}, err
	}
	s, err := readSnapshot(q, epic, list)
	if err != nil {
		return Binding{}, err
	}
	return snapshotBinding(s, generation)
}

func snapshotBinding(s Snapshot, generation int) (Binding, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return Binding{}, err
	}
	return Binding{Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), Generation: generation, Snapshot: &s}, nil
}

const memberQuery = `SELECT i.id,i.kind,i.parent_id,coalesce(p.lane,i.lane,''),i.sequence,
 CASE WHEN i.kind='task' AND i.sequence IS NULL THEN i.priority END
 FROM issues i LEFT JOIN issues parent ON parent.id=i.parent_id
 LEFT JOIN projection_planned_lanes p ON p.issue_id=i.id
 WHERE (i.kind='task' AND i.parent_id=?) OR (i.kind='subtask' AND parent.parent_id=?)
 ORDER BY i.id`

func readSnapshot(q db.Queryer, epic string, validations []Validation) (Snapshot, error) {
	s := Snapshot{Tasks: []TaskBinding{}, BlockedBy: []string{}, Validations: validations}
	rows, err := q.Query(`SELECT coalesce(m.scheduling,'prioritised') FROM issues i LEFT JOIN epic_metadata m ON m.issue_id=i.id WHERE i.id=? AND i.kind='epic'`, epic)
	if err != nil {
		return s, err
	}
	if rows.Next() {
		err = rows.Scan(&s.Scheduling)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return s, err
	}
	if s.Scheduling == "" {
		return s, fmt.Errorf("epic %s not found", epic)
	}
	rows, err = q.Query(memberQuery, epic, epic)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		t := TaskBinding{Criteria: []Criterion{}, BlockedBy: []string{}, Blocks: []string{}}
		if err := rows.Scan(&t.ID, &t.Kind, &t.ParentID, &t.Lane, &t.Sequence, &t.Priority); err != nil {
			_ = rows.Close()
			return s, err
		}
		s.Tasks = append(s.Tasks, t)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return s, err
	}
	members := make(map[string]*TaskBinding, len(s.Tasks))
	for i := range s.Tasks {
		members[s.Tasks[i].ID] = &s.Tasks[i]
	}
	if err := readCriteria(q, epic, members); err != nil {
		return s, err
	}
	err = readBlockingLinks(q, epic, &s, members)
	return s, err
}

func readCriteria(q db.Queryer, epic string, members map[string]*TaskBinding) error {
	rows, err := q.Query(`SELECT c.issue_id,c.id,c.ordinal,c.text FROM acceptance_criteria c
 JOIN issues i ON i.id=c.issue_id LEFT JOIN issues parent ON parent.id=i.parent_id
 WHERE (i.kind='task' AND i.parent_id=?) OR (i.kind='subtask' AND parent.parent_id=?)
 ORDER BY c.issue_id,c.ordinal,c.id`, epic, epic)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var c Criterion
		if err := rows.Scan(&id, &c.ID, &c.Ordinal, &c.Text); err != nil {
			return err
		}
		task := members[id]
		if task == nil {
			return fmt.Errorf("epic plan changed while reading criteria for %s", id)
		}
		task.Criteria = append(task.Criteria, c)
	}
	return rows.Err()
}

func readBlockingLinks(q db.Queryer, epic string, s *Snapshot, members map[string]*TaskBinding) error {
	rows, err := q.Query(`WITH members AS (
 SELECT i.id FROM issues i LEFT JOIN issues p ON p.id=i.parent_id
 WHERE i.id=? OR (i.kind='task' AND i.parent_id=?) OR (i.kind='subtask' AND p.parent_id=?)
 ), pairs AS (
 SELECT from_id AS blocker,to_id AS target FROM links WHERE relation='blocks' AND from_type='issue' AND to_type='issue'
 UNION
 SELECT to_id,from_id FROM links WHERE relation='blocked_by' AND from_type='issue' AND to_type='issue'
 ) SELECT blocker,target FROM pairs WHERE blocker IN members OR target IN members ORDER BY blocker,target`, epic, epic, epic)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var blocker, target string
		if err := rows.Scan(&blocker, &target); err != nil {
			return err
		}
		if t := members[blocker]; t != nil {
			t.Blocks = append(t.Blocks, target)
		}
		if t := members[target]; t != nil {
			t.BlockedBy = append(t.BlockedBy, blocker)
		}
		if target == epic {
			s.BlockedBy = append(s.BlockedBy, blocker)
		}
	}
	return rows.Err()
}
