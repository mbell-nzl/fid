package mergerecord

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

const (
	Automatic = "automatic"
	Manual    = "manual"
	Unclear   = "unclear"
	Merged    = "merged"
	Refused   = "refused"
	Unknown   = "unknown"
)

const AttemptKeyPattern = `^[A-Za-z0-9_-]{1,128}$`

var attemptKeyPattern = regexp.MustCompile(AttemptKeyPattern)

func ValidAttemptKey(key string) bool { return attemptKeyPattern.MatchString(key) }

// Outcome is immutable evidence from the attempt's actor. An unknown result
// can be followed by a definitive result; a definitive result is final.
type Outcome struct {
	ID          string `json:"id"`
	IntentID    string `json:"intent_id"`
	Outcome     string `json:"outcome"`
	MergeCommit string `json:"merge_commit"`
	Actor       string `json:"actor"`
	At          string `json:"at"`
}

func (o Outcome) Validate(intent Intent) error {
	if o.ID == "" || o.IntentID != intent.ID || o.Actor != intent.Actor || intent.AttemptKey == "" {
		return fmt.Errorf("outcome requires its attempt and actor")
	}
	if o.Outcome == Merged {
		if !shaPattern.MatchString(o.MergeCommit) {
			return fmt.Errorf("merged outcome requires a merge commit")
		}
	} else if (o.Outcome != Refused && o.Outcome != Unknown) || o.MergeCommit != "" {
		return fmt.Errorf("invalid merge attempt outcome or commit")
	}
	at, err := time.Parse(time.RFC3339, o.At)
	start, startErr := time.Parse(time.RFC3339, intent.At)
	if err != nil || startErr != nil || at.Before(start) {
		return fmt.Errorf("outcome precedes its attempt or has invalid time")
	}
	return validateTimes(o.At)
}

func IntentByID(conn Reader, id string) (Intent, error) {
	return readIntent(conn, `SELECT record_json FROM automatic_merge_intents WHERE id=?`, id)
}

func IntentByKey(conn Reader, key string) (Intent, error) {
	return readIntent(conn, `SELECT record_json FROM automatic_merge_intents WHERE json_extract(record_json,'$.attempt_key')=?`, key)
}

func readIntent(conn Reader, query, key string) (Intent, error) {
	var raw string
	var intent Intent
	if err := conn.QueryRow(query, key).Scan(&raw); err != nil {
		return intent, err
	}
	err := json.Unmarshal([]byte(raw), &intent)
	return intent, err
}

func ReadOutcome(conn Reader, intent, outcome string) (Outcome, error) {
	return scanOutcome(conn.QueryRow(`SELECT id,intent_id,outcome,merge_commit,actor,at FROM automatic_merge_outcomes WHERE intent_id=? AND outcome=?`, intent, outcome))
}

func LatestOutcome(conn Reader, intent string) (Outcome, error) {
	return scanOutcome(conn.QueryRow(`SELECT id,intent_id,outcome,merge_commit,actor,at FROM automatic_merge_outcomes WHERE intent_id=? ORDER BY rowid DESC LIMIT 1`, intent))
}

func scanOutcome(row *sql.Row) (Outcome, error) {
	var o Outcome
	err := row.Scan(&o.ID, &o.IntentID, &o.Outcome, &o.MergeCommit, &o.Actor, &o.At)
	return o, err
}

// ResolveAttribution reads the evidence available now, leaving historical
// observations exactly as recorded. New records carry the attribution field
// even when manual. Later outcomes refine the displayed fact, not the Event.
func ResolveAttribution(conn Reader, m Merge) (Merge, error) {
	if m.Attribution == "" {
		return m, nil
	}
	m.Attribution, m.Automatic, m.IntentID = Manual, false, ""
	rows, err := conn.Query(`SELECT i.id,COALESCE(o.outcome,'unknown'),COALESCE(o.merge_commit,'')
 FROM automatic_merge_intents i LEFT JOIN automatic_merge_outcomes o
 ON o.rowid=(SELECT max(rowid) FROM automatic_merge_outcomes WHERE intent_id=i.id)
 WHERE i.handoff_id=? AND i.head=? ORDER BY i.rowid`, m.HandoffID, m.HeadSHA)
	if err != nil {
		return m, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, outcome, commit string
		if err := rows.Scan(&id, &outcome, &commit); err != nil {
			return m, err
		}
		if outcome == Merged && commit == m.MergeCommit {
			m.Attribution, m.Automatic, m.IntentID = Automatic, true, id
			return m, nil
		}
		if outcome == Unknown {
			m.Attribution = Unclear
		}
	}
	return m, rows.Err()
}

// Kind reports the classification of an observation. Legacy records retain
// their original classification, even when they have no attribution field.
func (m Merge) Kind() string {
	if m.Attribution != "" {
		return m.Attribution
	}
	if m.Automatic {
		return Automatic
	}
	return Manual
}

// MergeSuffix describes the available attribution in text.
func MergeSuffix(attribution string, automatic bool) string {
	if automatic {
		return " automatically"
	}
	switch attribution {
	case Manual:
		return " manually"
	case Unclear:
		return " (attribution unclear)"
	default:
		return ""
	}
}
