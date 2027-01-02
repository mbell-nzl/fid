package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// EpicCIWaiting reports an unsettled default-branch or PR CI observation before any merge
// permission or attempt can be recorded. A failed or mismatching completed
// observation remains a refusal.
type EpicCIWaiting struct{ Message string }

func (e *EpicCIWaiting) Error() string { return e.Message }

// EpicCI identifies the current workflow attempt and its tested merge tree.
// The six job receipts belong to that attempt and to the exact PR head.
type EpicCI struct {
	RunID        int64   `json:"run_id"`
	Attempt      int64   `json:"attempt"`
	ArtifactID   int64   `json:"artifact_id"`
	TestedCommit string  `json:"tested_commit"`
	Tree         string  `json:"tree"`
	CheckIDs     []int64 `json:"check_ids"`
}

// EpicPRCI establishes successful checks on the PR head and proves that the
// full CI workflow tested the reviewed tree for this pair of PR endpoints.
func (client *Client) EpicPRCI(ctx context.Context, pr PullRequest, tree string, required []string) (EpicCI, error) {
	if pr.BaseRef != client.branch || !pr.BaseRepository.Equal(client.repo) || pr.State != "OPEN" || !oidPattern.MatchString(pr.HeadSHA) || !oidPattern.MatchString(pr.BaseSHA) || !oidPattern.MatchString(tree) {
		return EpicCI{}, fmt.Errorf("invalid epic PR CI identity")
	}
	required = append(slices.Clone(required), EpicRequiredChecks()...)
	// A newly opened PR can have no registered workflow or check runs yet.
	// Inspect the workflow first so missing checks are decisive only after
	// it has completed. Still validate any checks already visible.
	run, workflowErr := client.epicWorkflow(ctx, pr)
	var waiting *EpicCIWaiting
	if workflowErr != nil && !errors.As(workflowErr, &waiting) {
		return EpicCI{}, workflowErr
	}
	checks, err := client.epicHeadChecks(ctx, pr.HeadSHA, required, waiting == nil)
	if err != nil {
		return EpicCI{}, err
	}
	if workflowErr != nil {
		return EpicCI{}, workflowErr
	}
	quality, err := client.epicJobs(ctx, pr, run, checks)
	if err != nil {
		return EpicCI{}, err
	}
	attestation, err := client.epicTestedTree(ctx, pr, run, quality, tree)
	if err != nil {
		return EpicCI{}, err
	}
	for _, name := range EpicRequiredChecks() {
		attestation.CheckIDs = append(attestation.CheckIDs, checks[name].ID)
	}
	return attestation, nil
}

func (client *Client) latestEpicWorkflow(ctx context.Context, pr PullRequest) (WorkflowRun, error) {
	ci, err := client.commitCI(ctx, pr.HeadSHA, "&branch="+url.QueryEscape(pr.HeadRef)+"&event=pull_request", defaultRunsProjection)
	if err != nil {
		return WorkflowRun{}, err
	}
	var current WorkflowRun
	for _, run := range ci.Runs {
		if run.HeadSHA != pr.HeadSHA || run.HeadBranch != pr.HeadRef || run.Event != "pull_request" {
			return WorkflowRun{}, unavailable(MalformedResponse, "workflow run differs from requested PR head", nil)
		}
		if run.Path == ".github/workflows/ci.yml" && (run.ID > current.ID || run.ID == current.ID && run.Attempt > current.Attempt) {
			current = run
		}
	}
	if current.ID == 0 || current.Status != "completed" {
		return WorkflowRun{}, &EpicCIWaiting{Message: "latest pull request CI workflow has no successful completion"}
	}
	return current, nil
}

// EpicWorkflowFailed identifies a completed failed CI workflow. A fix still
// requires a confirmed required job on that workflow's exact PR and attempt.
type EpicWorkflowFailed struct{}

func (*EpicWorkflowFailed) Error() string {
	return "latest pull request CI workflow has no successful completion"
}

func (client *Client) epicWorkflow(ctx context.Context, pr PullRequest) (WorkflowRun, error) {
	current, err := client.latestEpicWorkflow(ctx, pr)
	if err != nil {
		return WorkflowRun{}, err
	}
	if current.Conclusion == "failure" {
		return WorkflowRun{}, &EpicWorkflowFailed{}
	}
	if current.Conclusion != "success" {
		return WorkflowRun{}, fmt.Errorf("latest pull request CI workflow has no successful completion")
	}
	if err := client.requireWorkflowPR(ctx, current, pr); err != nil {
		return WorkflowRun{}, err
	}
	return current, nil
}

func (client *Client) requireWorkflowPR(ctx context.Context, run WorkflowRun, pr PullRequest) error {
	data, err := client.api(ctx, fmt.Sprintf("actions/runs/%d", run.ID), "{id, run_attempt, head_sha, head_branch, event, path, status, conclusion, pull_requests}")
	if err != nil {
		return err
	}
	type ref struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}
	var observed struct {
		WorkflowRun
		PullRequests []struct {
			Number int64 `json:"number"`
			Head   ref   `json:"head"`
			Base   ref   `json:"base"`
		} `json:"pull_requests"`
	}
	if err := requiredObject(data, &observed, "id", "run_attempt", "head_sha", "head_branch", "event", "path", "status", "conclusion", "pull_requests"); err != nil {
		return err
	}
	if observed.ID != run.ID || observed.Attempt != run.Attempt || observed.HeadSHA != run.HeadSHA || observed.HeadBranch != run.HeadBranch || observed.Event != run.Event || observed.Path != run.Path || observed.Status != run.Status || observed.Conclusion != run.Conclusion {
		return fmt.Errorf("PR CI workflow changed during observation")
	}
	for _, candidate := range observed.PullRequests {
		if candidate.Number == pr.Number && candidate.Head == (ref{pr.HeadRef, pr.HeadSHA}) && candidate.Base == (ref{pr.BaseRef, pr.BaseSHA}) {
			return nil
		}
	}
	return fmt.Errorf("CI workflow has no matching pull request and endpoints")
}

type epicJob struct {
	ID          int64     `json:"id"`
	RunID       int64     `json:"run_id"`
	Name        string    `json:"name"`
	Head        string    `json:"head_sha"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	CheckRunURL string    `json:"check_run_url"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
}

func (client *Client) epicJobs(ctx context.Context, pr PullRequest, run WorkflowRun, checks map[string]epicCheckRun) (epicJob, error) {
	pages, err := client.epicPages(ctx, fmt.Sprintf("actions/runs/%d/attempts/%d/jobs?per_page=100", run.ID, run.Attempt))
	if err != nil {
		return epicJob{}, err
	}
	jobs, err := epicCollection[epicJob](pages, "jobs")
	if err != nil {
		return epicJob{}, err
	}
	byName := map[string]epicJob{}
	seen := map[int64]bool{}
	for _, job := range jobs {
		if job.ID <= 0 || seen[job.ID] || job.RunID != run.ID || job.Head != pr.HeadSHA || job.Name == "" || job.Status != "completed" {
			return epicJob{}, unavailable(MalformedResponse, "job differs from successful CI attempt", nil)
		}
		seen[job.ID] = true
		if slices.Contains(EpicRequiredChecks(), job.Name) {
			checkURL := "https://api.github.com/repos/" + client.repo.String() + "/check-runs/" + strconv.FormatInt(checks[job.Name].ID, 10)
			if byName[job.Name].ID != 0 || job.Conclusion != "success" || !strings.EqualFold(job.CheckRunURL, checkURL) {
				return epicJob{}, fmt.Errorf("CI job %s does not match the successful head check", job.Name)
			}
			byName[job.Name] = job
		}
	}
	for _, name := range EpicRequiredChecks() {
		if byName[name].ID == 0 {
			return epicJob{}, fmt.Errorf("CI attempt lacks job %s", name)
		}
	}
	quality := byName["quality"]
	if quality.StartedAt.IsZero() || quality.CompletedAt.IsZero() || quality.CompletedAt.Before(quality.StartedAt) {
		return epicJob{}, fmt.Errorf("CI quality job lacks valid execution times")
	}
	return quality, nil
}
