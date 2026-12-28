package epicplan

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/db"
)

// Changes compares the last approval plus its recorded blocker exceptions
// with today's plan. Each exception grants exactly the plan that was recorded
// when the blocker was linked, and only that new link to an existing task.
func changes(q db.Queryer, a Approval, current Binding) ([]string, error) {
	if a.Binding.Snapshot == nil {
		return []string{"previous approval covered validations only. Approve the full plan"}, nil
	}
	expected := *a.Binding.Snapshot
	expected.Tasks = slices.Clone(expected.Tasks)
	exceptions, err := readExceptions(q, a.ID)
	if err != nil {
		return nil, err
	}
	for _, e := range exceptions {
		expected.Tasks = append(expected.Tasks, e.Task)
	}
	// A recorded link may target another discovered blocker, regardless of
	// the order in which the two issues were filed.
	for _, e := range exceptions {
		if t := expected.Task(e.Target); t != nil {
			t.BlockedBy = append(slices.Clone(t.BlockedBy), e.Task.ID)
			slices.Sort(t.BlockedBy)
			t.BlockedBy = slices.Compact(t.BlockedBy)
		}
	}
	result := snapshotChanges(expected, *current.Snapshot, exceptions)
	if a.Binding.Generation != current.Generation && slices.Equal(expected.Validations, current.Snapshot.Validations) {
		result = append(result, "validation list changed")
	}
	return result, nil
}

// SnapshotChanges describes differences between two recorded full plans.
func SnapshotChanges(expected, now Snapshot) []string {
	return snapshotChanges(expected, now, nil)
}

func snapshotChanges(expected, now Snapshot, exceptions []blockerException) []string {
	result := []string{}
	if expected.Scheduling != now.Scheduling {
		result = append(result, "epic scheduling changed")
	}
	if !slices.Equal(expected.BlockedBy, now.BlockedBy) {
		result = append(result, "epic blockers changed")
	}
	result = append(result, taskChanges(expected.Tasks, now.Tasks)...)
	result = append(result, validationChanges(expected.Validations, now.Validations)...)
	result = append(result, documentChanges(expected.Documents, now.Documents, exceptions)...)
	return result
}

func taskChanges(before, after []TaskBinding) []string {
	result := []string{}
	prior := Snapshot{Tasks: before}
	next := Snapshot{Tasks: after}
	for _, t := range after {
		old := prior.Task(t.ID)
		if old == nil {
			result = append(result, t.ID+" added to plan")
			continue
		}
		fields := []string{}
		for _, field := range []struct {
			name    string
			changed bool
		}{
			{"parent", t.ParentID != old.ParentID || t.Kind != old.Kind},
			{"planned lane", t.Lane != old.Lane},
			{"sequence", !reflect.DeepEqual(t.Sequence, old.Sequence)},
			{"priority", !reflect.DeepEqual(t.Priority, old.Priority)},
			{"criteria", !slices.Equal(t.Criteria, old.Criteria)},
			{"blocking links", !slices.Equal(t.BlockedBy, old.BlockedBy) || !slices.Equal(t.Blocks, old.Blocks)},
		} {
			if field.changed {
				fields = append(fields, field.name)
			}
		}
		if len(fields) != 0 {
			result = append(result, t.ID+" "+strings.Join(fields, ", ")+" changed")
		}
	}
	for _, t := range before {
		if next.Task(t.ID) == nil {
			result = append(result, t.ID+" removed from plan")
		}
	}
	return result
}

func validationChanges(before, after []Validation) []string {
	result := []string{}
	for _, v := range after {
		index := slices.IndexFunc(before, func(old Validation) bool { return old.ID == v.ID })
		if index == -1 {
			result = append(result, v.ID+" validation added")
		} else if v != before[index] {
			result = append(result, v.ID+" validation changed")
		}
	}
	for _, v := range before {
		if !slices.ContainsFunc(after, func(now Validation) bool { return now.ID == v.ID }) {
			result = append(result, v.ID+" validation removed")
		}
	}
	return result
}

type blockerException struct {
	Task   TaskBinding
	Target string
}

func readExceptions(q db.Queryer, approval string) ([]blockerException, error) {
	rows, err := q.Query(`SELECT target_id,plan_json FROM epic_blocker_exceptions WHERE decision_id=? AND target_id IS NOT NULL ORDER BY rowid`, approval)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []blockerException
	for rows.Next() {
		var e blockerException
		var raw string
		if err := rows.Scan(&e.Target, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &e.Task); err != nil {
			return nil, fmt.Errorf("read blocker exception: %w", err)
		}
		result = append(result, e)
	}
	return result, rows.Err()
}
