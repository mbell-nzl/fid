package reviewrecord

import "fmt"

// AnswersAfterChanges identifies answers to open majors recorded after the
// task's latest CHANGES round. Review and finding-response aggregates each
// have one event, so their insertion order in the admission index is journal
// order, including when both events have the same timestamp or are replayed.
func AnswersAfterChanges(conn Queryer, rounds []RoundView) (map[string]bool, error) {
	var changes string
	for _, r := range rounds {
		if r.Verdict == "CHANGES" {
			changes = r.ID
		}
	}
	answers := map[string]bool{}
	if changes == "" {
		return answers, nil
	}
	for _, r := range rounds {
		for _, f := range r.Findings {
			if !f.Open || f.Severity != "major" {
				continue
			}
			for _, response := range f.Responses {
				var after bool
				if err := conn.QueryRow(`SELECT answer.rowid > changes.rowid
					FROM projection_aggregates answer, projection_aggregates changes
					WHERE answer.type='finding-response' AND answer.id=? AND changes.type='review' AND changes.id=?`,
					response.ID, changes).Scan(&after); err != nil {
					return nil, fmt.Errorf("read answer order: %w", err)
				}
				answers[response.ID] = after
			}
		}
	}
	return answers, nil
}
