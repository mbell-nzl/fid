package issues

import (
	"database/sql"
	"fmt"

	"github.com/mbell-nzl/fid/internal/issuestate"
)

const ReadCollectionLimit = 10000

type IssueSummary struct {
	Lane           *string  `json:"lane"`
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Title          string   `json:"title"`
	Summary        *string  `json:"summary"`
	Status         string   `json:"status"`
	StatusCategory string   `json:"status_category"`
	WorkflowID     string   `json:"workflow_id"`
	ParentID       *string  `json:"parent_id"`
	Priority       *int     `json:"priority"`
	Sequence       *int     `json:"sequence"`
	SpecMDPath     *string  `json:"spec_md_path"`
	Revision       int      `json:"revision"`
	Labels         []string `json:"labels"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
}

type IssueDetail struct {
	IssueSummary
	AcceptanceCriteria []ReadAcceptanceCriterion `json:"acceptance_criteria"`
	EditedAt           *string                   `json:"edited_at"`
}

type ReadAcceptanceCriterion struct {
	ID      string `json:"id"`
	Ordinal int    `json:"ordinal"`
	Text    string `json:"text"`
}

type ResultLimitExceededError struct {
	Collection string
	Limit      int
	Observed   int
}

func (err *ResultLimitExceededError) Error() string {
	return fmt.Sprintf("%s contains %d items, exceeding limit %d", err.Collection, err.Observed, err.Limit)
}

func ReadIssueDetail(options GetOptions) (IssueDetail, error) {
	conn, registry, err := openIssueRead(options, "get issue")
	if err != nil {
		return IssueDetail{}, err
	}
	defer closeIssueDB(conn)
	return readIssueDetail(conn, registry, options.ID)
}

func readIssueDetail(conn *sql.DB, registry *issuestate.Registry, id string) (IssueDetail, error) {
	issue, err := readIssue(conn, registry, id)
	if err != nil {
		return IssueDetail{}, err
	}
	detail := issueDetailFromIssue(issue)
	detail.EditedAt, err = lastIssueEdit(conn, id)
	if err != nil {
		return IssueDetail{}, err
	}
	return detail, nil
}

func ListIssueSummaries(options ListOptions) ([]IssueSummary, error) {
	conn, registry, err := openIssueList(options)
	if err != nil {
		return nil, err
	}
	defer closeIssueDB(conn)
	items, err := readIssueList(conn, registry, options)
	if err != nil {
		return nil, err
	}
	if err := EnforceReadCollectionLimit("issues", len(items)); err != nil {
		return nil, err
	}
	summaries := make([]IssueSummary, 0, len(items))
	for _, item := range items {
		issue, err := readIssue(conn, registry, item.ID)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, issueDetailFromIssue(issue).IssueSummary)
	}
	return summaries, nil
}

func EnforceReadCollectionLimit(collection string, observed int) error {
	if observed > ReadCollectionLimit {
		return &ResultLimitExceededError{Collection: collection, Limit: ReadCollectionLimit, Observed: observed}
	}
	return nil
}

func issueDetailFromIssue(issue Issue) IssueDetail {
	criteria := make([]ReadAcceptanceCriterion, 0, len(issue.AcceptanceCriteria))
	for _, criterion := range issue.AcceptanceCriteria {
		criteria = append(criteria, ReadAcceptanceCriterion(criterion))
	}
	return IssueDetail{
		IssueSummary: IssueSummary{
			Lane:           issue.Lane,
			ID:             issue.ID,
			Kind:           issue.Kind,
			Title:          issue.Title,
			Summary:        issue.Summary,
			Status:         issue.Status,
			StatusCategory: issue.StatusCategory,
			WorkflowID:     issue.WorkflowID,
			ParentID:       issue.ParentID,
			Priority:       issue.Priority,
			Sequence:       issue.Sequence,
			SpecMDPath:     issue.SpecMDPath,
			Revision:       issue.Revision,
			Labels:         append([]string{}, issue.Labels...),
			CreatedAt:      requiredReadTimestamp(issue.CreatedAt),
			UpdatedAt:      requiredReadTimestamp(issue.UpdatedAt),
		},
		AcceptanceCriteria: criteria,
	}
}

func requiredReadTimestamp(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
