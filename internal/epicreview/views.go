package epicreview

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type View struct {
	Record
	Current bool    `json:"current"`
	Sealed  bool    `json:"sealed,omitempty"`
	Answer  *Answer `json:"answer,omitempty"`
}

type Evidence struct {
	Binding  *epicrecord.LandingBinding `json:"binding,omitempty"`
	Records  []View                     `json:"records"`
	Complete bool                       `json:"complete"`
}

func decodeRecord(raw string) (Record, error) {
	var r Record
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return r, err
	}
	if err := r.Validate(); err != nil {
		return r, err
	}
	if r.Evidence == nil {
		return r, fmt.Errorf("epic landing review %s lacks frozen evidence from an earlier rehearsal build; use a fresh rehearsal ledger", r.ID)
	}
	return r, nil
}

func read(q reviewrecord.Queryer, runID string) ([]Record, error) {
	return readRecords(q.Query(`SELECT record_json FROM epic_landing_reviews WHERE epic_run_id=? ORDER BY rowid`, runID))
}

func readRecords(rows *sql.Rows, err error) ([]Record, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []Record
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		r, err := decodeRecord(raw)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}

func readAnswer(q reviewrecord.Queryer, judgeID string) (*Answer, error) {
	var raw string
	err := q.QueryRow(`SELECT record_json FROM epic_landing_review_answers WHERE judge_id=?`, judgeID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Answer
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return nil, err
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	return &a, nil
}

// Visible returns a receipt safe for human and JSON output. Even provenance,
// reviewer attribution and verification text from a sealed judge are hidden.
func Visible(q reviewrecord.Queryer, r Record, current *epicrecord.LandingBinding) (View, error) {
	v := View{Record: r, Current: current != nil && r.Landing != nil && *r.Landing == *current}
	if r.Kind != Judge {
		return v, nil
	}
	answer, err := readAnswer(q, r.ID)
	if err != nil {
		return View{}, err
	}
	if answer != nil {
		if answer.JudgeID != r.ID || answer.Binding != r.Binding {
			return View{}, fmt.Errorf("epic judge answer binding differs")
		}
		v.Answer = answer
		return v, nil
	}
	v.Sealed = true
	v.Record = Record{ID: r.ID, Kind: Judge, Binding: r.Binding, Landing: r.Landing}
	return v, nil
}

// Read returns historical receipts for a run and counts only the supplied
// current binding. A nil binding (for example, offline or paused) counts none.
// Completeness is evidence presence; it does not authorize landing or expose
// the judge's verdict.
func Read(q reviewrecord.Queryer, runID string, current *epicrecord.LandingBinding) (Evidence, error) {
	result := Evidence{Binding: current, Records: []View{}}
	records, err := read(q, runID)
	if err != nil {
		return Evidence{}, err
	}
	counting := map[string]Record{}
	for _, r := range records {
		visible, err := Visible(q, r, current)
		if err != nil {
			return Evidence{}, err
		}
		result.Records = append(result.Records, visible)
		if visible.Current {
			counting[r.Kind] = r
		}
	}
	result.Complete = reviewsComplete(counting) && counting[Judge].ID != ""
	return result, nil
}

// FixReview resolves the exact recorded review that returned this landing.
// Only a primary or separate CHANGES receipt can authorize a review fix.
func FixReview(q reviewrecord.Queryer, binding epicrecord.LandingBinding, id string) (Record, error) {
	records, err := read(q, binding.RunID)
	if err != nil {
		return Record{}, err
	}
	current := map[string]Record{}
	for _, r := range records {
		if *r.Landing == binding {
			current[r.Kind] = r
		}
	}
	if nextReview(current) == "changes" {
		for _, kind := range []string{Primary, Separate} {
			r := current[kind]
			if r.ID == id && r.Review != nil && r.Review.Verdict == "CHANGES" {
				return r, nil
			}
		}
	}
	return Record{}, fmt.Errorf("whole-epic fix requires the changes review of its exact landing binding")
}
