package epicwork

import (
	"context"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestStartingCIRequiresRepositoryAndDefaultBranch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, repo, ref, want string }{
		{"invalid repository", "invalid", "origin/main", "invalid GitHub origin repository"},
		{"missing default branch", "owner/practice", "origin/", "GitHub reader needs origin repository and its locally known default branch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			preview := PreApprovalPreview{Repository: tc.repo, Base: policy.Source{Ref: tc.ref, Commit: strings.Repeat("a", 40)}}
			runner := func(context.Context, []string, []string) github.Result {
				t.Fatal("invalid starting identity reached GitHub")
				return github.Result{}
			}
			if _, err := observeStartingCI(t.Context(), runner, preview); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("starting CI observation: %v; want %q", err, tc.want)
			}
		})
	}
}
