//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestV1StuckFixtureJourney(t *testing.T) {
	t.Parallel()
	bin := filepath.Join(t.TempDir(), "stage-v1")
	build := exec.Command("go", "build", "-o", bin, "./cmd/fixtures/v1-stuck-task")
	build.Dir = integrationRepositoryRoot()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	offlineBin := t.TempDir()
	gitScript := "#!/bin/sh\nfor arg do\n case \"$arg\" in clone|fetch|push|pull|ls-remote) echo 'fixture git transport refused' >&2; exit 97;; esac\ndone\nexec '" + strings.ReplaceAll(realGit, "'", "'\"'\"'") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(offlineBin, "git"), []byte(gitScript), 0o700); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	home, configHome := filepath.Join(base, "home"), filepath.Join(base, "config")
	for _, dir := range []string{home, configHome} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sentinel"), []byte("unchanged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stage := exec.Command(bin)
	stage.Dir = base
	stage.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+configHome, "TMPDIR="+base, "GIT_DIR="+home, "GIT_WORK_TREE="+configHome, "PATH="+offlineBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := stage.CombinedOutput()
	if err != nil {
		t.Fatalf("stage fixture: %v\n%s", err, out)
	}
	printed := func(label string) string {
		t.Helper()
		for line := range strings.SplitSeq(string(out), "\n") {
			if value, ok := strings.CutPrefix(line, label+": "); ok {
				return value
			}
		}
		t.Fatalf("missing %s in fixture output:\n%s", label, out)
		return ""
	}
	root, start, cfg := printed("Fixture directory"), printed("Start directory"), printed("User config directory")
	task, epic := printed("Stuck task"), printed("Epic")
	for _, path := range []string{root, start, cfg} {
		rel, err := filepath.Rel(gittest.ResolvedPath(t, base), path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			t.Fatalf("fixture path %q outside temporary parent %s", path, base)
		}
	}
	if !strings.Contains(string(out), "export XDG_CONFIG_HOME=") || !strings.Contains(string(out), "rm -rf --") {
		t.Fatalf("missing setup/cleanup instructions: %s", out)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(integrationFIDBinary(t), args...)
		cmd.Dir = start
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+cfg, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fid %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	status := fixtureResult(t, run("--json", "status"))
	items := status["needs_you"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["kind"] != "hold-lapsed" || items[0].(map[string]any)["subject"].(map[string]any)["id"] != task || len(status["warnings"].([]any)) != 0 {
		t.Fatalf("fixture asks for something besides the stuck task: %v", status)
	}
	text := run("status")
	if !strings.Contains(text, "NEEDS YOU") || !strings.Contains(text, "fid takeover "+task) {
		t.Fatalf("no visible way forward:\n%s", text)
	}
	shown := fixtureResult(t, run("--json", "show", task))
	working := shown["working"].(map[string]any)
	heartbeat, err := time.Parse(time.RFC3339, working["last_heartbeat_at"].(string))
	if err != nil || time.Since(heartbeat) <= time.Hour || working["lapsed"] != true || working["actor"] != "agent:sol-builder" || working["last_heartbeat_at"] != working["since"] || len(shown["questions"].([]any)) != 0 || shown["kept"].(map[string]any)["reason"] != nil {
		t.Fatalf("builder did not die mid-build: %v (%v)", shown, err)
	}
	commit, dirty := fixtureGit(t, start, "rev-parse", "HEAD"), fixtureGit(t, start, "diff")
	file := readP21File(t, filepath.Join(start, "greeting.txt"))
	if !strings.Contains(fixtureGit(t, start, "log", "-1", "--format=%s"), "Begin the greeting") || !strings.Contains(dirty, "+Work in progress") {
		t.Fatalf("missing half-done work: commit %s, diff %s", commit, dirty)
	}
	run("takeover", task, "--actor", "human:mark", "--reason", "Continue the builder's work")
	after := fixtureResult(t, run("--json", "show", task))
	if after["working"].(map[string]any)["actor"] != "human:mark" || !strings.Contains(run("show", task), "here, since") {
		t.Fatalf("person did not become holder: %v", after)
	}
	if fixtureGit(t, start, "rev-parse", "HEAD") != commit || fixtureGit(t, start, "diff") != dirty || string(readP21File(t, filepath.Join(start, "greeting.txt"))) != string(file) {
		t.Fatal("takeover changed the builder's work")
	}
	// Prove the real binary points to the recipe and supplies its committed text in JSON.
	recipe := readV1Recipe(t)
	repo := filepath.Join(root, "project")
	path := filepath.Join(repo, "docs", "recipes", "v1-stuck-task.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, recipe, 0o600); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, repo, "add", "docs")
	fixtureGit(t, repo, "-c", "user.name=fid fixture test", "-c", "user.email=fid@example.test", "-c", "core.hooksPath="+os.DevNull, "-c", "commit.gpgsign=false", "commit", "-qm", "Add validation recipe")
	fixtureGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	run("epic", "validation", "add", epic, "--claim", "Control the stuck task", "--verifier", "human", "--recipe", "docs/recipes/v1-stuck-task.md", "--actor", "human:mark", "--idempotency-key", "recipe")
	epicText := run("show", epic)
	if !strings.Contains(strings.Join(strings.Fields(epicText), " "), "V1 Control the stuck task · human · missing · docs/recipes/v1-stuck-task.md") {
		t.Fatalf("show epic omitted the recipe reference:\n%s", epicText)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(recipe)), "\n") {
		if line != "" && strings.Contains(epicText, line) {
			t.Errorf("show epic printed recipe line %q:\n%s", line, epicText)
		}
	}
	validations := fixtureResult(t, run("--json", "show", epic))["validations"].([]any)
	if validations[0].(map[string]any)["recipe_text"] != string(recipe) {
		t.Fatalf("show JSON omitted the committed recipe: %v", validations)
	}
	for _, dir := range []string{home, configHome} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != "sentinel" || string(readP21File(t, filepath.Join(dir, "sentinel"))) != "unchanged" {
			t.Fatalf("fixture or fid touched external config %s: %v (%v)", dir, entries, err)
		}
	}
}

func fixtureResult(t *testing.T, text string) map[string]any {
	t.Helper()
	var envelope struct {
		Contract string         `json:"contract_version"`
		Result   map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil || envelope.Contract != "fid-cli.v2" {
		t.Fatalf("invalid fixture response: %s (%v)", text, err)
	}
	return envelope.Result
}

func readV1Recipe(t *testing.T) []byte {
	t.Helper()
	return readP21File(t, filepath.Join(integrationRepositoryRoot(), "docs", "recipes", "v1-stuck-task.md"))
}

func TestV1RecipeDoesNotGiveAwayTheCommands(t *testing.T) {
	t.Parallel()
	text := strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(string(readV1Recipe(t)), "`", "")), " "))
	for _, command := range []string{"fid status", "fid takeover"} {
		if strings.Contains(text, command) {
			t.Errorf("recipe gives away %q", command)
		}
	}
}

func fixtureGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, stderr := closureRun(t, root, "git", args...)
	if stderr != "" {
		t.Fatalf("git %v: %s", args, stderr)
	}
	return out
}
