package github

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// EpicFailure identifies a failed required Actions job on a landing draft.
// The containing repair records the exact PR, head, base and approval.
type EpicFailure struct {
	Check      string `json:"check"`
	RunID      int64  `json:"run_id"`
	Attempt    int64  `json:"attempt"`
	JobID      int64  `json:"job_id"`
	CheckRunID int64  `json:"check_run_id"`
}

func (f EpicFailure) Valid() bool {
	return slices.Contains(EpicRequiredChecks(), f.Check) && f.RunID > 0 && f.Attempt > 0 && f.JobID > 0 && f.CheckRunID > 0
}

func (f EpicFailure) JobURL(repo Repository) string {
	return fmt.Sprintf("https://github.com/%s/actions/runs/%d/job/%d", repo.String(), f.RunID, f.JobID)
}

// ConfirmEpicPRFailure repeats the observation of the current workflow and
// its failed job, including the draft's endpoints. A stale, uncorroborated or
// superseded failure cannot create repair work.
func (client *Client) ConfirmEpicPRFailure(ctx context.Context, pr PullRequest) (*EpicFailure, error) {
	first, err := client.observeEpicFailure(ctx, pr)
	if err != nil || first == nil {
		return nil, err
	}
	second, err := client.observeEpicFailure(ctx, pr)
	if err != nil {
		return nil, err
	}
	if second == nil || *first != *second {
		return nil, &EpicCIWaiting{Message: "landing CI failure changed during confirmation"}
	}
	return first, nil
}

func (client *Client) observeEpicFailure(ctx context.Context, pr PullRequest) (*EpicFailure, error) {
	fresh, err := client.EpicLandingPR(ctx, pr.URL)
	if err != nil {
		return nil, err
	}
	if fresh.HeadSHA != pr.HeadSHA || fresh.BaseSHA != pr.BaseSHA || fresh.HeadRef != pr.HeadRef {
		return nil, fmt.Errorf("landing draft changed during failure observation")
	}
	run, err := client.latestEpicWorkflow(ctx, pr)
	if err != nil {
		return nil, err
	}
	if run.Conclusion != "failure" {
		return nil, &EpicCIWaiting{Message: "landing CI failure was superseded"}
	}
	checks, err := client.latestEpicChecks(ctx, pr.HeadSHA)
	if err != nil {
		return nil, err
	}
	var failed []string
	for _, name := range EpicRequiredChecks() {
		check := checks[name]
		if check.Conclusion == "failure" && check.App.ID == actionsAppID {
			failed = append(failed, name)
		}
	}
	if len(failed) == 0 {
		return nil, nil
	}
	if err := client.requireWorkflowPR(ctx, run, pr); err != nil {
		return nil, err
	}
	pages, err := client.epicPages(ctx, fmt.Sprintf("actions/runs/%d/attempts/%d/jobs?per_page=100", run.ID, run.Attempt))
	if err != nil {
		return nil, err
	}
	jobs, err := epicCollection[epicJob](pages, "jobs")
	if err != nil {
		return nil, err
	}
	for _, name := range failed {
		check := checks[name]
		checkURL := "https://api.github.com/repos/" + client.repo.String() + "/check-runs/" + strconv.FormatInt(check.ID, 10)
		var found *EpicFailure
		for _, job := range jobs {
			if job.Name != name {
				continue
			}
			if found != nil || job.ID <= 0 || job.RunID != run.ID || job.Head != pr.HeadSHA ||
				job.Status != "completed" || job.Conclusion != "failure" || !strings.EqualFold(job.CheckRunURL, checkURL) {
				return nil, fmt.Errorf("failed CI job %s differs from the current head check", name)
			}
			found = &EpicFailure{Check: name, RunID: run.ID, Attempt: run.Attempt, JobID: job.ID, CheckRunID: check.ID}
		}
		if found != nil && found.Valid() {
			return found, nil
		}
	}
	return nil, nil
}
