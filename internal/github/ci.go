package github

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type Verdict string

const (
	Green    Verdict = "green"
	Waiting  Verdict = "waiting"
	NotGreen Verdict = "not-green"
)

type IgnoreReason string

const (
	WrongHead  IgnoreReason = "different-head"
	WrongEvent IgnoreReason = "different-event"
	Superseded IgnoreReason = "superseded"
	Skipped    IgnoreReason = "skipped"
)

type WorkflowRun struct {
	ID         int64        `json:"id"`
	Attempt    int64        `json:"run_attempt"`
	WorkflowID int64        `json:"workflow_id"`
	Name       string       `json:"name"`
	Path       string       `json:"path"`
	Event      string       `json:"event"`
	HeadBranch string       `json:"head_branch,omitempty"`
	HeadSHA    string       `json:"head_sha"`
	Status     string       `json:"status"`
	Conclusion string       `json:"conclusion"`
	URL        string       `json:"html_url"`
	Ignored    IgnoreReason `json:"-"`
}

type CI struct {
	Commit  string
	Runs    []WorkflowRun
	Verdict Verdict
	// NotGreen identifies each selected workflow with a completed non-success
	// conclusion. All observations, including ignored ones, remain in Runs.
	NotGreen []WorkflowRun
}

// EvaluateCI applies the shared merge-CI rule to complete adapter observations.
func EvaluateCI(sha string, observed []WorkflowRun) CI {
	facts := CI{Commit: sha, Runs: slices.Clone(observed), Verdict: Waiting}
	latest := make(map[int64]WorkflowRun)
	for _, run := range facts.Runs {
		if run.HeadSHA != sha || run.Event != "push" {
			continue
		}
		previous, exists := latest[run.WorkflowID]
		// Run IDs order distinct executions; attempts order reruns of one ID.
		if !exists || run.ID > previous.ID || run.ID == previous.ID && run.Attempt > previous.Attempt {
			latest[run.WorkflowID] = run
		}
	}
	count, waiting := 0, false
	for i := range facts.Runs {
		run := &facts.Runs[i]
		chosen := latest[run.WorkflowID]
		switch {
		case run.HeadSHA != sha:
			run.Ignored = WrongHead
		case run.Event != "push":
			run.Ignored = WrongEvent
		case run.ID != chosen.ID || run.Attempt != chosen.Attempt:
			run.Ignored = Superseded
		case run.Status == "completed" && run.Conclusion == "skipped":
			run.Ignored = Skipped
		default:
			count++
			if run.Status != "completed" {
				waiting = true
			} else if run.Conclusion != "success" {
				facts.NotGreen = append(facts.NotGreen, *run)
			}
		}
	}
	switch {
	case len(facts.NotGreen) > 0:
		facts.Verdict = NotGreen
	case count > 0 && !waiting:
		facts.Verdict = Green
	}
	return facts
}

// ValidateGreenCI checks a recorded observation without consulting GitHub.
// Replay can validate its identity and verdict, but does not repeat the read.
func ValidateGreenCI(repo Repository, branch, sha string, runs []WorkflowRun) error {
	if branch == "" || !oidPattern.MatchString(sha) {
		return fmt.Errorf("invalid CI commit")
	}
	seen := map[[2]int64]bool{}
	identities := map[int64]WorkflowRun{}
	for _, run := range runs {
		key := [2]int64{run.ID, run.Attempt}
		prior, found := identities[run.ID]
		if !validWorkflow(run) || run.HeadSHA != sha || run.HeadBranch != branch || run.Event != "push" || !strings.EqualFold(run.URL, "https://github.com/"+repo.String()+"/actions/runs/"+strconv.FormatInt(run.ID, 10)) || seen[key] || found && (prior.WorkflowID != run.WorkflowID || prior.HeadSHA != run.HeadSHA || prior.Event != run.Event) {
			return fmt.Errorf("invalid or duplicate CI run")
		}
		seen[key], identities[run.ID] = true, run
	}
	verdict := EvaluateCI(sha, runs).Verdict
	if verdict == Waiting {
		return &EpicCIWaiting{Message: fmt.Sprintf("default branch CI is not green at %s (waiting)", sha)}
	}
	if verdict != Green {
		return fmt.Errorf("default branch CI is not green at %s", sha)
	}
	return nil
}
