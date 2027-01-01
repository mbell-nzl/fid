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
	ci, err := ValidateDefaultCI(repo, branch, sha, runs)
	if err != nil {
		return err
	}
	if ci.Verdict == NotGreen {
		return &DefaultCIRed{CI: ci}
	}
	if ci.Verdict != Green {
		return &EpicCIWaiting{Message: fmt.Sprintf("default branch CI is not green at %s", sha)}
	}
	return nil
}

// DefaultCIRed carries a validated completed failure; waiting and malformed
// observations cannot produce a durable stop.
type DefaultCIRed struct{ CI CI }

func (e *DefaultCIRed) Error() string {
	return fmt.Sprintf("default branch CI is not green at %s", e.CI.Commit)
}

// ValidateDefaultCI validates the complete default-push observation before
// distinguishing green, red and waiting results.
func ValidateDefaultCI(repo Repository, branch, sha string, runs []WorkflowRun) (CI, error) {
	if branch == "" || !oidPattern.MatchString(sha) {
		return CI{}, fmt.Errorf("invalid CI commit")
	}
	seen := map[[2]int64]bool{}
	identities := map[int64]WorkflowRun{}
	for _, run := range runs {
		key := [2]int64{run.ID, run.Attempt}
		prior, found := identities[run.ID]
		if !validWorkflow(run) || run.HeadSHA != sha || run.HeadBranch != branch || run.Event != "push" || !strings.EqualFold(run.URL, "https://github.com/"+repo.String()+"/actions/runs/"+strconv.FormatInt(run.ID, 10)) || seen[key] || found && (prior.WorkflowID != run.WorkflowID || prior.HeadSHA != run.HeadSHA || prior.Event != run.Event) {
			return CI{}, fmt.Errorf("invalid or duplicate CI run")
		}
		seen[key], identities[run.ID] = true, run
	}
	return EvaluateCI(sha, runs), nil
}
