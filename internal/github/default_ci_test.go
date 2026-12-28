package github

import (
	"context"
	"fmt"
	"testing"
)

func TestDefaultCommitCIRequiresGreenPushOnDefaultBranch(t *testing.T) {
	t.Parallel()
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
				assertRead(t, ctx, args, env, apiArgs(ciEndpoint(1)+"&branch=main&event=push", defaultRunsProjection))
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
