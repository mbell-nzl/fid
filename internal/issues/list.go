package issues

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/issuestate"
)

type ListOptions struct {
	WorkspaceRoot  string
	MigrationsFS   fs.FS
	Kind           string
	Status         string
	StatusCategory string
	EpicID         string
	Labels         []string
	Lane           string
	Search         string
	Priorities     []int
	Order          string
}

type ListItem struct {
	ID             string  `json:"id"`
	Kind           string  `json:"kind"`
	Title          string  `json:"title"`
	Status         string  `json:"status"`
	StatusCategory string  `json:"status_category"`
	ParentID       *string `json:"parent_id"`
	Priority       *int    `json:"priority"`
}

type UnsupportedListOrderError struct {
	Order          string
	SupportedOrder []string
}

func (err *UnsupportedListOrderError) Error() string {
	if err == nil {
		return "<nil>"
	}
	return fmt.Sprintf("unsupported issue list order %q; supported orders: %s", err.Order, strings.Join(err.SupportedOrder, ", "))
}

var supportedListOrders = []string{"sequence", "priority", "created", "updated"}

// openIssueList checks freshness once and opens the projection and workflow
// registry for all rows in a list. The caller closes conn.
func openIssueList(options ListOptions) (*sql.DB, *issuestate.Registry, error) {
	if strings.TrimSpace(options.WorkspaceRoot) == "" {
		return nil, nil, fmt.Errorf("list issues: workspace root is required")
	}
	if options.MigrationsFS == nil {
		return nil, nil, fmt.Errorf("list issues: migrations dir is required")
	}
	if err := validateListOptions(options); err != nil {
		return nil, nil, err
	}

	if _, err := ensureIssueProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return nil, nil, err
	}

	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.DatabaseFileName))
	if err != nil {
		return nil, nil, err
	}
	registry, err := issuestate.Load(conn)
	if err != nil {
		closeIssueDB(conn)
		return nil, nil, fmt.Errorf("list issues: load workflow registry: %w", err)
	}
	return conn, registry, nil
}

func readIssueList(conn *sql.DB, registry *issuestate.Registry, options ListOptions) ([]ListItem, error) {
	query, args, err := issueListQuery(options)
	if err != nil {
		return nil, err
	}
	var titleSearch *regexp.Regexp
	if options.Search != "" {
		titleSearch, err = regexp.Compile("(?i)" + regexp.QuoteMeta(options.Search))
		if err != nil {
			return nil, fmt.Errorf("compile issue title search: %w", err)
		}
	}

	rows, err := conn.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	defer closeIssueRows(rows)

	items := []ListItem{}
	for rows.Next() {
		var (
			item       ListItem
			workflowID string
			parentID   sql.NullString
			priority   sql.NullInt64
		)
		if err := rows.Scan(
			&item.ID,
			&item.Kind,
			&item.Title,
			&item.Status,
			&workflowID,
			&parentID,
			&priority,
		); err != nil {
			return nil, fmt.Errorf("scan issue list row: %w", err)
		}
		if titleSearch != nil && !titleSearch.MatchString(item.Title) {
			continue
		}

		item.StatusCategory, err = registryStatusCategory(registry, workflowID, item.Status)
		if err != nil {
			return nil, err
		}
		if category := strings.TrimSpace(options.StatusCategory); category != "" && item.StatusCategory != category {
			continue
		}
		item.ParentID = nullStringPointer(parentID)
		item.Priority = nullIntPointer(priority)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate issue list rows: %w", err)
	}

	return items, nil
}

func SupportedListOrders() []string {
	return append([]string(nil), supportedListOrders...)
}

func issueListQuery(options ListOptions) (string, []any, error) {
	whereParts := []string{}
	args := []any{}

	if kind := strings.TrimSpace(options.Kind); kind != "" {
		whereParts = append(whereParts, "ie.kind = ?")
		args = append(args, kind)
	}
	if status := strings.TrimSpace(options.Status); status != "" {
		whereParts = append(whereParts, "ie.status = ?")
		args = append(args, status)
	}
	if epicID := strings.TrimSpace(options.EpicID); epicID != "" {
		whereParts = append(whereParts, "ie.parent_id = ?")
		args = append(args, epicID)
	}
	if options.Lane != "" {
		whereParts = append(whereParts, "ie.lane = ?")
		args = append(args, options.Lane)
	}
	labelPlaceholders := make([]string, 0, len(options.Labels))
	seenLabels := make(map[string]bool, len(options.Labels))
	for _, raw := range options.Labels {
		label := strings.TrimSpace(raw)
		if label == "" || seenLabels[label] {
			continue
		}
		seenLabels[label] = true
		labelPlaceholders = append(labelPlaceholders, "?")
		args = append(args, label)
	}
	if len(labelPlaceholders) > 0 {
		whereParts = append(whereParts, `(SELECT COUNT(*) FROM issue_labels il
			WHERE il.issue_id = ie.id AND il.label IN (`+strings.Join(labelPlaceholders, ", ")+`)) = ?`)
		args = append(args, len(labelPlaceholders))
	}
	if len(options.Priorities) > 0 {
		priorityPlaceholders := make([]string, 0, len(options.Priorities))
		for _, priority := range options.Priorities {
			priorityPlaceholders = append(priorityPlaceholders, "?")
			args = append(args, priority)
		}
		whereParts = append(whereParts, "ie.priority IN ("+strings.Join(priorityPlaceholders, ", ")+")")
	}
	query := strings.Builder{}
	query.WriteString(`
		SELECT
			ie.id,
			ie.kind,
			ie.title,
			ie.status,
			ie.workflow_id,
			ie.parent_id,
			ie.priority
		FROM issues_enriched ie
	`)
	if len(whereParts) > 0 {
		query.WriteString("\nWHERE ")
		query.WriteString(strings.Join(whereParts, "\n  AND "))
	}

	orderClause, err := issueListOrderClause(options.Order)
	if err != nil {
		return "", nil, err
	}
	query.WriteString("\nORDER BY ")
	query.WriteString(orderClause)

	return query.String(), args, nil
}

func issueListOrderClause(order string) (string, error) {
	switch strings.TrimSpace(order) {
	case "", "created":
		return "ie.created_at ASC, ie.id ASC", nil
	case "updated":
		return "ie.updated_at ASC, ie.id ASC", nil
	case "priority":
		return "ie.priority IS NULL ASC, ie.priority ASC, ie.created_at ASC, ie.id ASC", nil
	case "sequence":
		return "ie.sequence IS NULL ASC, ie.sequence ASC, ie.created_at ASC, ie.id ASC", nil
	default:
		return "", &UnsupportedListOrderError{
			Order:          strings.TrimSpace(order),
			SupportedOrder: SupportedListOrders(),
		}
	}
}

func ParsePriorityFilter(value string) ([]int, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, nil
	}

	parts := strings.Split(trimmed, ",")
	if len(parts) > 6 {
		return nil, fmt.Errorf("priority filter accepts at most 6 values")
	}
	priorities := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, part := range parts {
		priorityValue := strings.TrimSpace(part)
		if priorityValue == "" {
			return nil, fmt.Errorf("priority filter contains an empty value")
		}
		priority, err := strconv.Atoi(priorityValue)
		if err != nil {
			return nil, fmt.Errorf("priority filter %q is not an integer", priorityValue)
		}
		if priority < 0 || priority > 5 {
			return nil, fmt.Errorf("priority filter %d is outside 0..5", priority)
		}
		if seen[priority] {
			return nil, fmt.Errorf("priority filter contains duplicate value %d", priority)
		}
		seen[priority] = true
		priorities = append(priorities, priority)
	}

	return priorities, nil
}

func validateListOptions(options ListOptions) error {
	if options.Lane != "" && laneRank(options.Lane) == 0 {
		return fmt.Errorf("unsupported issue lane %q", options.Lane)
	}
	if kind := strings.TrimSpace(options.Kind); kind != "" && kind != "epic" && kind != "task" && kind != "subtask" {
		return fmt.Errorf("unsupported issue kind %q", kind)
	}
	if category := strings.TrimSpace(options.StatusCategory); category != "" && category != "unstarted" && category != "started" && category != "completed" && category != "cancelled" {
		return fmt.Errorf("unsupported issue status category %q", category)
	}
	if status := strings.TrimSpace(options.Status); status != "" {
		for index, character := range status {
			if (character < 'a' || character > 'z') && (index == 0 || ((character < '0' || character > '9') && character != '_')) {
				return fmt.Errorf("invalid issue status %q", status)
			}
		}
	}
	return nil
}
