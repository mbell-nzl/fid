package journal

import (
	"database/sql"
	"fmt"
)

// ValidateIssueUpdateResult checks receipt fields before a stored update
// result is returned by a keyed retry.
func ValidateIssueUpdateResult(raw string) error {
	_, err := decodeIssueUpdateResult(raw)
	return err
}

func decodeIssueUpdateResult(raw string) (issueUpdateRetryJSON, error) {
	var result issueUpdateRetryJSON
	if err := unmarshalCurrentJSON(raw, &result); err != nil {
		return result, fmt.Errorf("decode stored Issue update result: %w", err)
	}
	if err := validateIssueReceiptSummary(result.Issue.Summary); err != nil {
		return result, fmt.Errorf("invalid Issue update result: %w", err)
	}
	for _, change := range result.Changes {
		switch change.Field {
		case "lane":
			if !validTaskLane(change.To) {
				return result, fmt.Errorf("invalid lane change result: to must be routine, standard or assured")
			}
			if change.From != nil && !validTaskLane(change.From) {
				return result, fmt.Errorf("invalid lane change result: from must be null, routine, standard or assured")
			}
		case "summary":
			if err := validateIssueReceiptSummary(change.From); err != nil {
				return result, fmt.Errorf("invalid summary change from: %w", err)
			}
			if err := validateIssueReceiptSummary(change.To); err != nil {
				return result, fmt.Errorf("invalid summary change to: %w", err)
			}
		}
	}
	return result, nil
}

// ValidateIssueTransitionResult checks receipt fields before a stored
// transition result is returned by a keyed retry.
func ValidateIssueTransitionResult(raw string) error {
	_, err := decodeIssueTransitionResult(raw)
	return err
}

func decodeIssueTransitionResult(raw string) (issueObjectRetryJSON, error) {
	var result issueObjectRetryJSON
	if err := unmarshalCurrentJSON(raw, &result); err != nil {
		return result, fmt.Errorf("decode stored Issue transition result: %w", err)
	}
	if err := validateIssueReceiptSummary(result.Issue.Summary); err != nil {
		return result, fmt.Errorf("invalid Issue transition result: %w", err)
	}
	return result, nil
}

func validateIssueReceiptSummary(value any) error {
	switch summary := value.(type) {
	case nil:
		return nil
	case string:
		return validateStoredIssueSummary(summary)
	default:
		return fmt.Errorf("summary must be text or null")
	}
}

// Bind receipt data against the projection as it stood at this Event. The
// current issue may have changed again by the time its caller retries.
func validateIssueMutationReceipt(tx *sql.Tx, event Event) error {
	if event.Idempotency == nil || (event.EventType != "issue.updated" && event.EventType != "issue.transitioned") {
		return nil
	}

	before, err := readIssueReceiptPriorSummary(tx, event.Aggregate.ID)
	if err != nil {
		return err
	}
	after := before
	for _, effect := range event.Effects {
		if summary, sets := effect.Values["summary"]; effect.Table == "issues" && sets {
			after = summary
		}
	}

	// The Event grammar puts the keyed receipt in the last Effect.
	raw, _ := event.Effects[len(event.Effects)-1].Values["result_json"].(string)
	if event.EventType == "issue.transitioned" {
		result, err := decodeIssueTransitionResult(raw)
		if err != nil {
			return err
		}
		return bindIssueReceiptSummary(event, result.Issue.Summary, after)
	}
	result, err := decodeIssueUpdateResult(raw)
	if err != nil {
		return err
	}
	if err := bindIssueReceiptSummary(event, result.Issue.Summary, after); err != nil {
		return err
	}
	return bindIssueSummaryChange(event, result, before, after)
}

func readIssueReceiptPriorSummary(tx *sql.Tx, id string) (any, error) {
	var summary any
	err := tx.QueryRow(`SELECT summary FROM issues WHERE id=?`, id).Scan(&summary)
	if err == nil {
		return summary, nil
	}
	// Archive validation can project against a trusted schema older than
	// migration 50. Its Issues have no summary and its receipts must agree.
	var installed bool
	if schemaErr := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM pragma_table_info('issues') WHERE name='summary')`).Scan(&installed); schemaErr == nil && !installed {
		return nil, nil
	}
	return nil, fmt.Errorf("read Issue summary for mutation receipt: %w", err)
}

func bindIssueReceiptSummary(event Event, recorded, after any) error {
	if !currentValuesEqual(recorded, after) {
		return rowFailure(event, "idempotency_results", "result summary does not match the resulting Issue summary")
	}
	return nil
}

func bindIssueSummaryChange(event Event, result issueUpdateRetryJSON, before, after any) error {
	changed := !currentValuesEqual(before, after)
	seen := false
	for _, change := range result.Changes {
		if change.Field != "summary" {
			continue
		}
		if seen {
			return rowFailure(event, "idempotency_results", "duplicate summary change")
		}
		if !changed {
			return rowFailure(event, "idempotency_results", "unexpected summary change")
		}
		if !currentValuesEqual(change.From, before) || !currentValuesEqual(change.To, after) {
			return rowFailure(event, "idempotency_results", "summary change does not match the prior and resulting Issue summaries")
		}
		seen = true
	}
	if changed && !seen {
		return rowFailure(event, "idempotency_results", "summary change is missing")
	}
	return nil
}
