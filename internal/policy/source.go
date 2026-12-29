package policy

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicrecord"
)

type Source struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit,omitempty"`
}

type Loaded struct {
	Source    Source
	Effective Effective
}

// SourceError is a policy refusal, including the source ref/commit when known.
type SourceError struct {
	Problem            string
	Ref                string
	Commit             string
	remotesUnavailable bool
}

const (
	DefaultBranchFix = "git remote set-head origin <branch>"
	PolicyFileFix    = "fix .fid.toml on the default branch, merge it and git fetch"
	RemotesFix       = "check the repository: git remote -v"
)

func (err *SourceError) NextAction() string {
	if err.remotesUnavailable {
		return RemotesFix
	}
	if err.Commit == "" {
		return DefaultBranchFix
	}
	return PolicyFileFix
}

// Details returns the closed policy-unavailable details, with nulls for an
// unknown ref or commit.
func (err *SourceError) Details() map[string]any {
	var ref, commit any
	if err.Ref != "" {
		ref = err.Ref
	}
	if err.Commit != "" {
		commit = err.Commit
	}
	return map[string]any{"problem": err.Problem, "ref": ref, "commit": commit}
}

func (err *SourceError) Error() string { return err.Problem }

// Load uses only local git plumbing. It never consults the worktree or index,
// nor runs fetch. An origin with no known default is refused rather than guessed.
func Load(root string) (Loaded, error) {
	remotes, err := gitPolicy(root, "remote")
	if err != nil {
		return Loaded{}, &SourceError{Problem: fmt.Sprintf("couldn't list git remotes: %v", err), remotesUnavailable: true}
	}
	if !slices.Contains(strings.Fields(string(remotes)), "origin") {
		return builtInDefaults()
	}
	source, err := DefaultSource(root)
	if err != nil {
		return Loaded{}, err
	}
	return loadAt(root, source)
}

// EpicBlockedPathsAt reads only additional path restrictions from a resolved
// comparison source. The target branch can retain definitions of checks that
// main has since changed. Only Load can supply policy that grants permission.
func EpicBlockedPathsAt(root string, source Source) ([]string, error) {
	loaded, err := loadAt(root, source)
	if err != nil {
		return nil, err
	}
	if loaded.Source != source {
		return nil, sourceError(source, "epic branch check policy unavailable")
	}
	return loaded.Effective.EpicBlockedPaths(), nil
}

func loadAt(root string, source Source) (Loaded, error) {
	commit := source.Commit
	entry, err := gitPolicy(root, "ls-tree", commit, "--", config.ProjectIdentityFileName)
	if err != nil {
		return Loaded{}, sourceError(source, "read .fid.toml: %v", err)
	}
	if len(entry) == 0 {
		return builtInDefaults()
	}
	// Refuse a symlink or directory at the policy path, as identity readers do.
	if !strings.HasPrefix(string(entry), "100644 blob ") && !strings.HasPrefix(string(entry), "100755 blob ") {
		return Loaded{}, sourceError(source, "invalid .fid.toml: expected a regular file")
	}
	data, err := gitPolicy(root, "cat-file", "blob", commit+":"+config.ProjectIdentityFileName)
	if err != nil {
		return Loaded{}, sourceError(source, "read .fid.toml: %v", err)
	}
	file, err := config.DecodeProject(data)
	if err != nil {
		return Loaded{}, sourceError(source, "invalid .fid.toml: %s", strings.TrimPrefix(err.Error(), "parse .fid.toml: "))
	}
	return Loaded{Source: source, Effective: Resolve(file)}, nil
}

func builtInDefaults() (Loaded, error) {
	file, err := config.DecodeProject(nil)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{Source: Source{Ref: "built-in defaults"}, Effective: Resolve(file)}, nil
}

func sourceError(source Source, format string, args ...any) error {
	return &SourceError{Problem: fmt.Sprintf(format, args...), Ref: source.Ref, Commit: source.Commit}
}

func gitPolicy(root string, args ...string) ([]byte, error) {
	command := exec.Command("git", append([]string{"-C", root}, args...)...)
	// Read the exact committed objects: local replacement refs cannot supply
	// policy or evidence for a different tree. Never lazily fetch missing objects.
	command.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

func defaultRef(root string) (string, error) {
	target, err := gitPolicy(root, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	ref := strings.TrimSpace(string(target))
	if err != nil || !strings.HasPrefix(ref, "refs/remotes/origin/") || ref == "refs/remotes/origin/HEAD" {
		return "", sourceError(Source{}, "origin's default branch is unknown")
	}
	return ref, nil
}

// DefaultSource resolves only the local origin default ref, without fetching.
func DefaultSource(root string) (Source, error) {
	ref, err := defaultRef(root)
	if err != nil {
		return Source{}, err
	}
	commitBytes, err := gitPolicy(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		ref = strings.TrimPrefix(ref, "refs/remotes/")
		return Source{}, sourceError(Source{Ref: ref}, "origin's default branch %s does not exist", ref)
	}
	commit := strings.TrimSpace(string(commitBytes))
	return Source{Ref: strings.TrimPrefix(ref, "refs/remotes/"), Commit: commit}, nil
}

// ComparisonSource resolves a task's remote-tracking target. A recorded epic
// branch must exist locally in its own right. Policy callers use Load instead.
func ComparisonSource(root string, target *epicrecord.TaskTarget) (Source, error) {
	if target == nil {
		return DefaultSource(root)
	}
	source := Source{Ref: "origin/" + target.Branch}
	ref := "refs/remotes/" + source.Ref
	if !target.Valid() {
		return source, fmt.Errorf("invalid task target %s", source.Ref)
	}
	if _, err := gitPolicy(root, "check-ref-format", ref); err != nil {
		return source, fmt.Errorf("invalid task target %s: %w", source.Ref, err)
	}
	// Read the exact ref and its type together. rev-parse alone can DWIM a
	// missing full ref into a tag with that spelling. for-each-ref can list
	// descendants too, so require the exact name.
	raw, err := gitPolicy(root, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(objecttype)%00%(symref)", ref)
	if err != nil {
		return source, fmt.Errorf("task target %s is unavailable: %w", source.Ref, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Split(line, "\x00")
		if len(fields) != 4 || fields[0] != ref {
			continue
		}
		if fields[3] != "" {
			return source, fmt.Errorf("task target %s is a symbolic ref", source.Ref)
		}
		if fields[2] != "commit" {
			return source, fmt.Errorf("task target %s does not name a commit", source.Ref)
		}
		source.Commit = fields[1]
		return source, nil
	}
	return source, fmt.Errorf("task target %s is unavailable", source.Ref)
}
