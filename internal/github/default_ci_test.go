package github

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestDefaultCommitCIRequiresGreenPushOnDefaultBranch(t *testing.T) {
	t.Parallel()
	// The stub supplies these fields, so verify that the request asks for them.
	const expectedProjection = "{total_count, runs: [.workflow_runs[] | {id, run_attempt, workflow_id, name, path, event, head_sha, head_branch, status, conclusion, html_url}]}"
	green := sampleRun(1, 1, 1, "completed", "success")
	green.HeadBranch = "main"
	for _, tc := range []struct {
		name   string
		mutate func(*WorkflowRun)
		valid  bool
	}{
		{"green", func(*WorkflowRun) {}, true},
		{"branch missing", func(r *WorkflowRun) { r.HeadBranch = "" }, false},
		{"wrong branch", func(r *WorkflowRun) { r.HeadBranch = "feature" }, false},
		{"wrong event", func(r *WorkflowRun) { r.Event = "pull_request" }, false},
		{"wrong commit", func(r *WorkflowRun) { r.HeadSHA = headSHA }, false},
		{"skipped", func(r *WorkflowRun) { r.Conclusion = "skipped" }, false},
		{"red", func(r *WorkflowRun) { r.Conclusion = "failure" }, false},
		{"pending", func(r *WorkflowRun) { r.Conclusion, r.Status = "", "in_progress" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run := green
			tc.mutate(&run)
			client, err := New(Repository{Owner: "mbell-nzl", Name: "fid"}, "main", func(ctx context.Context, args, env []string) Result {
				assertRead(t, ctx, args, env, apiArgs(ciEndpoint(1)+"&branch=main&event=push", expectedProjection))
				return Result{Stdout: ciPage(t, 1, []WorkflowRun{run})}
			})
			if err != nil {
				t.Fatal(err)
			}
			facts, err := client.DefaultCommitCI(t.Context(), mergeSHA)
			if tc.valid && (err != nil || facts.Verdict != Green) || !tc.valid && err == nil {
				t.Fatalf("default branch CI = %+v, %v", facts, err)
			}
		})
	}
}

func TestDefaultTipChecksResponseIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ref, kind, sha string
		valid          bool
	}{
		{"refs/heads/main", "commit", mergeSHA, true},
		{"refs/heads/other", "commit", mergeSHA, false},
		{"refs/heads/main", "tag", mergeSHA, false},
		{"refs/heads/main", "commit", "wrong", false},
	} {
		t.Run(tc.ref+tc.kind+tc.sha, func(t *testing.T) {
			t.Parallel()
			client, err := New(Repository{Owner: "mbell-nzl", Name: "fid"}, "main", func(ctx context.Context, args, env []string) Result {
				assertRead(t, ctx, args, env, apiArgs("repos/mbell-nzl/fid/git/ref/heads/main", "{ref, object: {type: .object.type, sha: .object.sha}}"))
				return Result{Stdout: []byte(fmt.Sprintf(`{"ref":%q,"object":{"type":%q,"sha":%q}}`, tc.ref, tc.kind, tc.sha))}
			})
			if err != nil {
				t.Fatal(err)
			}
			sha, err := client.DefaultTip(t.Context())
			if tc.valid && (err != nil || sha != tc.sha) || !tc.valid && err == nil {
				t.Fatalf("default tip = %q, %v", sha, err)
			}
		})
	}
}

// Validate the recorded observation independently of the reader's filters.
// A green run alongside a malformed run cannot make the observation valid.
func TestDefaultGreenCIRecordedEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		mutate func(*string, *string, *[]WorkflowRun)
		valid  bool
	}{
		{"green", func(*string, *string, *[]WorkflowRun) {}, true},
		{"empty branch", func(branch, _ *string, runs *[]WorkflowRun) {
			*branch = ""
			(*runs)[0].HeadBranch, (*runs)[1].HeadBranch = "", ""
		}, false},
		{"invalid commit", func(_, sha *string, _ *[]WorkflowRun) { *sha = "invalid" }, false},
		{"invalid workflow", func(_, _ *string, runs *[]WorkflowRun) { (*runs)[1].Name = "" }, false},
		{"other commit", func(_, _ *string, runs *[]WorkflowRun) { (*runs)[1].HeadSHA = headSHA }, false},
		{"other branch", func(_, _ *string, runs *[]WorkflowRun) { (*runs)[1].HeadBranch = "feature" }, false},
		{"other event", func(_, _ *string, runs *[]WorkflowRun) { (*runs)[1].Event = "pull_request" }, false},
		{"other repository", func(_, _ *string, runs *[]WorkflowRun) {
			(*runs)[1].URL = "https://github.com/other/fid/actions/runs/2"
		}, false},
		{"duplicate attempt", func(_, _ *string, runs *[]WorkflowRun) { (*runs)[1] = (*runs)[0] }, false},
		{"inconsistent workflow ID", func(_, _ *string, runs *[]WorkflowRun) {
			(*runs)[1].ID = 1
			(*runs)[1].Attempt = 2
			(*runs)[1].URL = (*runs)[0].URL
		}, false},
		{"red latest", func(_, _ *string, runs *[]WorkflowRun) { (*runs)[1].Conclusion = "failure" }, false},
		{"no runs", func(_, _ *string, runs *[]WorkflowRun) { *runs = nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			branch, sha := "main", mergeSHA
			first, second := sampleRun(1, 1, 1, "completed", "success"), sampleRun(2, 1, 2, "completed", "success")
			first.HeadBranch, second.HeadBranch = branch, branch
			runs := []WorkflowRun{first, second}
			tc.mutate(&branch, &sha, &runs)
			err := ValidateGreenCI(Repository{Owner: "mbell-nzl", Name: "fid"}, branch, sha, runs)
			if (err == nil) != tc.valid {
				t.Fatalf("recorded CI = %v; valid = %t", err, tc.valid)
			}
			if (tc.name == "empty branch" || tc.name == "invalid commit") && err.Error() != "invalid CI commit" {
				t.Fatalf("recorded CI identity refusal = %v", err)
			}
		})
	}
}

func TestDefaultTipRejectsIncompleteResponse(t *testing.T) {
	t.Parallel()
	client, err := New(Repository{Owner: "mbell-nzl", Name: "fid"}, "main", func(context.Context, []string, []string) Result {
		return Result{Stdout: []byte(`{"ref":"refs/heads/main"}`)}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.DefaultTip(t.Context()); err == nil || !strings.Contains(err.Error(), "missing response field object") {
		t.Fatalf("incomplete default ref response: %v", err)
	}
}

func TestRequireDefaultBranch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, response, want string
	}{
		{"match", `{"full_name":"MBell-NZL/fid","default_branch":"main"}`, ""},
		{"changed", `{"full_name":"mbell-nzl/fid","default_branch":"epic/FID-a"}`, "default branch changed: expected main, got epic/FID-a"},
		{"case sensitive branch", `{"full_name":"mbell-nzl/fid","default_branch":"Main"}`, "default branch changed"},
		{"other repository", `{"full_name":"other/fid","default_branch":"main"}`, "another repository"},
		{"missing repository", `{"default_branch":"main"}`, "missing response field full_name"},
		{"missing branch", `{"full_name":"mbell-nzl/fid"}`, "missing response field default_branch"},
		{"empty branch", `{"full_name":"mbell-nzl/fid","default_branch":""}`, "default branch is empty"},
		{"ambiguous branch", `{"full_name":"mbell-nzl/fid","default_branch":"main","Default_Branch":"epic/FID-a"}`, "ambiguous JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Repository{Owner: "mbell-nzl", Name: "fid"}, "epic/FID-a", func(ctx context.Context, args, env []string) Result {
				assertRead(t, ctx, args, env, apiArgs("repos/mbell-nzl/fid", "{full_name, default_branch}"))
				return Result{Stdout: []byte(tc.response)}
			})
			if err != nil {
				t.Fatal(err)
			}
			err = client.RequireDefaultBranch(t.Context(), "main")
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("repository default branch = %v; want %q", err, tc.want)
			}
		})
	}
}
