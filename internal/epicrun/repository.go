package epicrun

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/mbell-nzl/fid/internal/github"
)

// Repository reads the same origin identity that the starting CI observation
// uses. A changed remote cannot keep the recorded run current.
func Repository(root string) (github.Repository, error) {
	cmd := exec.Command("git", "-C", root, "remote", "get-url", "origin")
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	out, err := cmd.Output()
	if err != nil {
		return github.Repository{}, fmt.Errorf("read origin: %w", err)
	}
	return github.ParseOrigin(strings.TrimSpace(string(out)))
}

// CheckIdentity compares the run's starting repository and default branch
// with the local identities, giving the pause reasons and re-approval refusal.
func CheckIdentity(run Record, repository, defaultRef string) ([]string, error) {
	var changes []string
	if repository != run.Repository {
		changes = append(changes, "origin repository changed or unavailable")
	}
	if defaultRef != run.Base.Ref {
		changes = append(changes, "default branch changed")
	}
	if len(changes) != 0 {
		return changes, fmt.Errorf("the run's repository or default branch changed; send the epic back for a fix, or refuse it")
	}
	return nil, nil
}

// ValidateBranch requires a run's target to be a branch of its own, distinct
// from the recorded default ref even when both point at the same commit.
func ValidateBranch(epic, branch, defaultRef string) error {
	if epic == "" || branch != "epic/"+epic || !strings.HasPrefix(defaultRef, "origin/") || defaultRef == "origin/" || defaultRef == "origin/HEAD" {
		return fmt.Errorf("invalid epic pre-approval branch identity")
	}
	if defaultRef == "origin/"+branch {
		return fmt.Errorf("epic branch %s is the default branch; pre-approval requires its own branch", branch)
	}
	return nil
}
