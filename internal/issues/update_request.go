package issues

import (
	"fmt"
	"sort"
	"strings"
)

type normalizedUpdateRequest struct {
	lane          *string
	title         *string
	summary       *string
	clearSummary  bool
	priority      *int
	clearPriority bool
	labels        *[]string
	specMDPath    *string
	clearSpecMD   bool
}

func normalizeUpdateRequest(options UpdateOptions) (normalizedUpdateRequest, error) {
	if options.ClearPriority && options.Priority != nil {
		return normalizedUpdateRequest{}, fmt.Errorf("update issue: --clear-priority and --priority are mutually exclusive")
	}
	if options.ClearSpecMD && options.SpecMDPath != nil {
		return normalizedUpdateRequest{}, fmt.Errorf("update issue: --clear-spec-md and --spec-md are mutually exclusive")
	}
	if options.ClearSummary && options.Summary != nil {
		return normalizedUpdateRequest{}, fmt.Errorf("update issue: --clear-summary and --summary are mutually exclusive")
	}
	summary, err := normalizeOptionalSummary(options.Summary)
	if err != nil {
		return normalizedUpdateRequest{}, fmt.Errorf("update issue: %w", err)
	}
	request := normalizedUpdateRequest{
		summary: summary, clearSummary: options.ClearSummary,
		priority: options.Priority, lane: options.Lane,
		clearPriority: options.ClearPriority, clearSpecMD: options.ClearSpecMD,
	}

	if options.Title != nil {
		title := strings.TrimSpace(*options.Title)
		if title == "" {
			return normalizedUpdateRequest{}, fmt.Errorf("update issue: title must not be blank")
		}
		request.title = &title
	}
	if options.Priority != nil && (*options.Priority < 0 || *options.Priority > 5) {
		return normalizedUpdateRequest{}, fmt.Errorf("update issue: priority must be between 0 and 5")
	}
	if options.Labels != nil {
		labels, err := normalizedLabels(*options.Labels)
		if err != nil {
			return normalizedUpdateRequest{}, fmt.Errorf("%s", strings.Replace(err.Error(), "create issue:", "update issue:", 1))
		}
		sort.Strings(labels)
		request.labels = &labels
	}
	if options.SpecMDPath != nil {
		specMDPath := strings.TrimSpace(*options.SpecMDPath)
		if specMDPath == "" {
			return normalizedUpdateRequest{}, fmt.Errorf("update issue: spec_md_path must not be blank")
		}
		request.specMDPath = &specMDPath
	}
	return request, nil
}

func issueUpdateArgv(issueID, actor, idempotencyKey string, request normalizedUpdateRequest, expectedRevision *int) []string {
	argv := []string{"fid", "issue", "update", issueID}
	if request.lane != nil {
		argv = append(argv, "--lane", *request.lane)
	}
	if request.title != nil {
		argv = append(argv, "--title", *request.title)
	}
	if request.summary != nil {
		argv = append(argv, "--summary", *request.summary)
	} else if request.clearSummary {
		argv = append(argv, "--clear-summary")
	}
	if request.priority != nil {
		argv = append(argv, "--priority", fmt.Sprintf("%d", *request.priority))
	} else if request.clearPriority {
		argv = append(argv, "--clear-priority")
	}
	if request.labels != nil {
		if len(*request.labels) == 0 {
			argv = append(argv, "--labels", "")
		}
		for _, label := range *request.labels {
			argv = append(argv, "--labels", label)
		}
	}
	if request.specMDPath != nil {
		argv = append(argv, "--spec-md", *request.specMDPath)
	} else if request.clearSpecMD {
		argv = append(argv, "--clear-spec-md")
	}
	if expectedRevision != nil {
		argv = append(argv, "--expected-revision", fmt.Sprintf("%d", *expectedRevision))
	}
	argv = append(argv, "--actor", actor, "--idempotency-key", idempotencyKey)
	return argv
}
