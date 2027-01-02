package github

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

type epicCheckRun struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Head        string    `json:"head_sha"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	CompletedAt time.Time `json:"completed_at"`
	App         struct {
		ID int64 `json:"id"`
	} `json:"app"`
}

// epicHeadChecks applies the ordinary loop's latest-completed check rule and
// requires all six Actions checks to have passed explicitly. Unfinished runs
// block even when an older attempt passed. Commit statuses may satisfy other
// configured checks, but cannot stand in for the six trusted Actions jobs.
// Missing jobs may still register while the workflow is unsettled.
func (client *Client) epicHeadChecks(ctx context.Context, pr PullRequest, required []string, requireComplete bool) (map[string]epicCheckRun, error) {
	head := pr.HeadSHA
	latest, err := client.latestEpicChecks(ctx, head)
	if err != nil {
		return nil, err
	}
	endpoint := "commits/" + head
	passed := map[string]bool{}
	for name, run := range latest {
		if run.Conclusion == "skipped" && !slices.Contains(required, name) {
			continue
		}
		if run.Conclusion != "success" {
			// A landing draft may have a failed shard or skipped dependent
			// job before the workflow settles. Continue validating the
			// observation; only a confirmed completed failure may return it.
			if pr.draft && !requireComplete && pendingLandingJob(run) {
				continue
			}
			return nil, fmt.Errorf("GitHub check %s: %s", name, run.Conclusion)
		}
		passed[name] = true
	}
	for _, name := range EpicRequiredChecks() {
		run, registered := latest[name]
		if registered && run.App.ID != actionsAppID || requireComplete && !passed[name] {
			return nil, fmt.Errorf("missing successful GitHub Actions check %s", name)
		}
	}
	if err := client.epicCommitStatuses(ctx, endpoint, head, passed); err != nil {
		return nil, err
	}
	for _, name := range required {
		if requireComplete && !passed[name] {
			return nil, fmt.Errorf("missing successful GitHub check %s", name)
		}
	}
	return latest, nil
}

func pendingLandingJob(run epicCheckRun) bool {
	if run.App.ID != actionsAppID || !slices.Contains(EpicRequiredChecks(), run.Name) {
		return false
	}
	switch run.Conclusion {
	case "failure", "cancelled", "skipped", "timed_out", "action_required", "neutral", "stale", "startup_failure":
		return true
	default:
		return false
	}
}

func (client *Client) epicCommitStatuses(ctx context.Context, endpoint, head string, passed map[string]bool) error {
	pages, err := client.epicPages(ctx, endpoint+"/status?per_page=100")
	if err != nil {
		return err
	}
	for _, page := range pages {
		var identity struct {
			SHA string `json:"sha"`
		}
		if err := json.Unmarshal(page, &identity); err != nil || identity.SHA != head {
			return unavailable(MalformedResponse, "commit status head differs", err)
		}
	}
	statuses, err := epicCollection[struct {
		Context string `json:"context"`
		State   string `json:"state"`
	}](pages, "statuses")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var waiting *EpicCIWaiting
	for _, status := range statuses {
		if status.Context == "" || seen[status.Context] {
			return fmt.Errorf("GitHub status %s lacks a unique successful result (%s)", status.Context, status.State)
		}
		seen[status.Context] = true
		switch status.State {
		case "success":
			passed[status.Context] = true
		case "pending", "expected":
			waiting = &EpicCIWaiting{Message: fmt.Sprintf("GitHub status %s is unsettled (%s)", status.Context, status.State)}
		default:
			return fmt.Errorf("GitHub status %s lacks a unique successful result (%s)", status.Context, status.State)
		}
	}
	if waiting != nil {
		return waiting
	}
	return nil
}

func (client *Client) latestEpicChecks(ctx context.Context, head string) (map[string]epicCheckRun, error) {
	pages, err := client.epicPages(ctx, "commits/"+head+"/check-runs?filter=all&per_page=100")
	if err != nil {
		return nil, err
	}
	runs, err := epicCollection[epicCheckRun](pages, "check_runs")
	if err != nil {
		return nil, err
	}
	latest := map[string]epicCheckRun{}
	seen := map[int64]bool{}
	for _, run := range runs {
		if run.Head != head || run.ID <= 0 || run.Name == "" || seen[run.ID] {
			return nil, unavailable(MalformedResponse, "invalid check run identity", nil)
		}
		seen[run.ID] = true
		if run.Status != "completed" || run.CompletedAt.IsZero() {
			return nil, &EpicCIWaiting{Message: fmt.Sprintf("GitHub check %s is unfinished", run.Name)}
		}
		prior := latest[run.Name]
		if run.CompletedAt.After(prior.CompletedAt) || run.CompletedAt.Equal(prior.CompletedAt) && run.ID > prior.ID {
			latest[run.Name] = run
		}
	}
	return latest, nil
}
