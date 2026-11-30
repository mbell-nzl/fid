package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/reviewpost"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestDeliveryAllowsWritersAndSerializesPosts(t *testing.T) {
	t.Parallel()
	f, task := canonicalReviewFixture(t)
	// Record with the existing offline adapter; all items remain pending.
	in := reviewInput()
	in["findings"] = []any{reviewFinding("minor")}
	first, _ := lifecycleResult(t, recordReviewTask(t, f, in, "delivery", "human:courier", task), "review.record")
	round := first["round"].(map[string]any)
	id := round["id"].(string)
	finding := round["findings"].([]any)[0].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "finding", "answer", finding, "--actor", "agent:builder", "--text", "Explained"), "finding.answer")
	started, release := make(chan struct{}), make(chan struct{})
	var listings, posts atomic.Int32
	run := func(_ context.Context, args, _ []string) github.Result {
		if args[0] == "api" {
			if listings.Add(1) == 1 {
				close(started)
				<-release
			}
			return github.Result{Stdout: []byte("[]")}
		}
		n := posts.Add(1)
		return github.Result{Stdout: []byte(fmt.Sprintf("https://github.com/mbell-nzl/fid/issues/63#issuecomment-%d", n))}
	}
	type outcome struct {
		r   reviewpost.Result
		err error
	}
	done := make(chan outcome, 2)
	deliver := func() {
		r, err := reviewpost.Round(t.Context(), f.workspace, fidmigrations.FS, id, run)
		done <- outcome{r, err}
	}
	go deliver()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("gh did not start")
	}
	go deliver()
	got := f.run("--json", "issue", "create", "--kind", "task", "--title", "Writer during gh", "--actor", "human:planner", "--idempotency-key", "during-gh")
	close(release)
	if got.err != nil {
		t.Errorf("write during gh: %v %s", got.err, got.stderr)
	}
	for range 2 {
		out := <-done
		if out.err != nil || len(out.r.Pending) != 0 || len(out.r.Posted) != 2 {
			t.Errorf("delivery=%+v", out)
		}
	}
	if posts.Load() != 2 {
		t.Fatalf("posts=%d, want one per item", posts.Load())
	}
	// Receipts survive replay and make subsequent retries entirely local.
	if r := f.run("rebuild"); r.err != nil {
		t.Fatal(r)
	}
	_, err := reviewpost.Round(t.Context(), f.workspace, fidmigrations.FS, id, func(context.Context, []string, []string) github.Result {
		t.Error("receipt retry contacted gh")
		return github.Result{Err: errors.New("unexpected gh")}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.run("--json", "status"); got.err != nil || strings.Contains(got.stdout, "review-post-pending") {
		t.Fatal(got)
	}
}
