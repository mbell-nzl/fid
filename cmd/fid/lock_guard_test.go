package main

import (
	"context"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/approvalwork"
	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/lockguard"
	"github.com/mbell-nzl/fid/internal/project"
)

func TestWriteLockGuardRejectsBlockingBoundaries(t *testing.T) {
	t.Parallel()
	for _, boundary := range []string{"prompt", "github", "git-network", "git-worktree", "git-head", "git-merge"} {
		t.Run(boundary, func(t *testing.T) {
			t.Parallel()
			f := reviewFixture(t)
			err := journal.WithLock(f.workspace, journal.LockOwner{Command: "deliberate violation"}, func(*journal.WriteLock) error {
				switch boundary {
				case "prompt":
					return approvalwork.WritePrompt(&strings.Builder{}, approvalwork.Preview{})
				case "github":
					client, err := github.NewCommenter(github.Repository{Owner: "mbell-nzl", Name: "fid"}, func(context.Context, []string, []string) github.Result {
						t.Error("guard invoked runner")
						return github.Result{}
					})
					if err != nil {
						return err
					}
					_, _, err = client.PostCommentVariants(t.Context(), "https://github.com/mbell-nzl/fid/pull/63", github.CommentBody{Marker: "marker", Body: "body"})
					return err
				case "git-worktree":
					_, err := project.ObserveRepository(f.workspace)
					return err
				case "git-head":
					_, err := project.ObserveHead(f.workspace)
					return err
				case "git-merge":
					_, err := defaultconflict.Inspect(f.workspace, "HOF-abcdef", "HEAD")
					return err
				default:
					return lockguard.Git([]string{"--git-dir=test", "fetch", "origin"})
				}
			})
			if err == nil || !strings.Contains(err.Error(), "under journal write lock") {
				t.Fatalf("guard accepted %s: %v", boundary, err)
			}
		})
	}
}
