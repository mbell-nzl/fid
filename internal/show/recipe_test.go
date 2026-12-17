package show

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestMain(m *testing.M) { os.Exit(gittest.Main(m)) }

func TestShowHumanRecipes(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS}); err != nil {
		t.Fatal(err)
	}
	recipe := "First line\n\n  keep indentation and " + strings.Repeat("long ", 20) + "\ncontrol\t\x1b\r\n"
	for name, data := range map[string]string{"recipe.md": recipe, "binary": "\x00\xff", "invalid-utf8": "\xff", "nul": "valid UTF-8\x00"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	git("config", "core.autocrlf", "false")
	git("add", ".")
	git("-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Recipes")
	git("update-ref", "refs/remotes/origin/trunk", "HEAD")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	// Neither a dirty recipe nor a file present only in the worktree counts.
	if err := os.WriteFile(filepath.Join(root, "recipe.md"), []byte("UNMERGED EDIT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "missing.md"), []byte("WORKTREE ONLY"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, Kind: "epic", Title: "Recipes", Scheduling: "prioritised", Actor: "human:mark", IdempotencyKey: "epic"})
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"recipe.md", "missing.md", "binary", "invalid-utf8", "nul"}
	for _, path := range paths {
		_, err := epicwork.Change(epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: e.ID, Actor: "human:mark", IdempotencyKey: path, Validation: epicplan.Validation{Claim: "Inspect " + path, Verifier: "human", Recipe: path}}, "add")
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := epicwork.Change(epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: e.ID, Actor: "human:mark", IdempotencyKey: "review", Validation: epicplan.Validation{Claim: "Review", Verifier: "review:code", Recipe: "recipe.md"}}, "add"); err != nil {
		t.Fatal(err)
	}
	r, err := Build(Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, ID: e.ID, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := WriteText(&out, r, display.Renderer{}, display.DefaultBoxWidth); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "              First line\n              \n              ") || !strings.Contains(text, strings.Repeat("long ", 20)) || !strings.Contains(text, `control\t\u001b\r`) || strings.Contains(text, "UNMERGED EDIT") || strings.Contains(text, "WORKTREE ONLY") {
		t.Fatalf("recipe text: %s", text)
	}
	if !strings.Contains(text, "missing.md: recipe unavailable") || !strings.Contains(text, "binary: recipe unavailable") {
		t.Fatalf("missing recipe explanation: %s", text)
	}
	for _, path := range []string{"invalid-utf8", "nul"} {
		if !strings.Contains(text, path+": recipe unavailable: not readable as text") {
			t.Errorf("missing unreadable-text explanation for %s: %s", path, text)
		}
	}
	raw, err := json.Marshal(r.Fields()["validations"])
	if err != nil {
		t.Fatal(err)
	}
	var views []map[string]any
	if err := json.Unmarshal(raw, &views); err != nil {
		t.Fatal(err)
	}
	if views[0]["recipe_text"] != recipe || views[1]["recipe_text"] != nil || views[1]["recipe_error"] == nil || views[2]["recipe_error"] == nil {
		t.Fatalf("recipe JSON: %s", raw)
	}
	for i, path := range paths[2:] {
		view := views[i+2]
		if value, present := view["recipe_text"]; !present || value != nil || view["recipe_error"] != "not readable as text" {
			t.Errorf("unreadable recipe %s JSON: %v", path, view)
		}
	}
	if _, present := views[len(paths)]["recipe_text"]; present {
		t.Fatalf("review validation gained recipe text: %s", raw)
	}
}
