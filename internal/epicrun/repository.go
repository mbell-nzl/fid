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
