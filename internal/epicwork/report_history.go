package epicwork

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/questions"
)

func (r *reportReader) readConflicts(task string) error {
	rows, err := r.conn.Query(`SELECT id,record_json FROM default_conflicts WHERE task_id=? ORDER BY rowid`, task)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	found := false
	for rows.Next() {
		found = true
		var id, raw string
		var record defaultconflict.Record
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return err
		}
		paths := record.ConflictingPaths
		if record.PathBytes != nil {
			paths = policy.PathsFromBytes(record.PathBytes)
		}
		quoted := make([]string, 0, len(paths))
		for _, path := range paths {
			quoted = append(quoted, strconv.Quote(path))
		}
		r.add(reportConflicts, task, "%s · %s · %s %s · hand-off %s · head %s · %s", id, record.Cause, record.DefaultRef, record.DefaultCommit, record.HandoffID, record.Head, strings.Join(quoted, ", "))
	}
	if !found {
		r.add(reportConflicts, task, "conflicts not known (no conflict observations recorded)")
	}
	return rows.Err()
}

func (r *reportReader) readQuestions(task string) error {
	history, err := questions.Read(r.conn, task)
	if err != nil {
		return err
	}
	if len(history) == 0 {
		r.add(reportQuestions, task, "question history not known (no questions recorded)")
	}
	for _, q := range history {
		r.add(reportQuestions, task, "%s · %s · %s · %s", q.ID, unknown(q.Asker), q.AskedAt, q.Text)
		if q.Answer == nil {
			resolution := "answer missing"
			if q.Resolution != nil {
				resolution += " (" + *q.Resolution + ")"
			}
			r.add(reportQuestions, task, "%s · %s", q.ID, resolution)
			continue
		}
		actor, err := r.answerActor(q.Answer.DecisionID)
		if err != nil {
			return err
		}
		// Older human-attributed answers may have been entered by the
		// orchestrator. The recorded actor is a fact; the actual speaker
		// cannot be established from that decision alone.
		attribution := "recorded answerer " + actor
		if !strings.HasPrefix(actor, "agent:") {
			attribution += " · actual answerer not known from legacy attribution"
		}
		r.add(reportQuestions, task, "%s · %s · %s · %s", q.ID, q.Answer.DecisionID, attribution, q.Answer.Text)
	}
	return nil
}

func (r *reportReader) answerActor(id string) (string, error) {
	var actor string
	err := r.conn.QueryRow(`SELECT actor FROM person_decisions WHERE id=?`, id).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return "not known", nil
	}
	return unknown(actor), err
}
