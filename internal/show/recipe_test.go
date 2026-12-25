package show

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	paths := []string{"recipe.md", "recipe.md", "missing.md", "binary", "invalid-utf8", "nul"}
	for i, path := range paths {
		claim := fmt.Sprintf("Inspect result %d", i+1)
		_, err := epicwork.Change(epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: e.ID, Actor: "human:mark", IdempotencyKey: claim, Validation: epicplan.Validation{Claim: claim, Verifier: "human", Recipe: path}}, "add")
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
	for _, body := range []string{"First line", "keep indentation", `control\t\u001b\r`, "UNMERGED EDIT", "WORKTREE ONLY"} {
		if strings.Contains(text, body) {
			t.Fatalf("show printed recipe content %q: %s", body, text)
		}
	}
	for _, row := range []string{
		"V1 Inspect result 1 · human · missing · recipe.md",
		"V2 Inspect result 2 · human · missing · recipe.md",
	} {
		if !strings.Contains(strings.Join(strings.Fields(text), " "), row) {
			t.Fatalf("show omitted validation %q: %s", row, text)
		}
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
	if len(views) != len(paths)+1 {
		t.Fatalf("validation count: %s", raw)
	}
	for _, view := range views[:2] {
		if errValue, present := view["recipe_error"]; view["recipe_text"] != recipe || !present || errValue != nil {
			t.Fatalf("shared recipe JSON: %s", raw)
		}
	}
	for i, path := range paths[2:] {
		view := views[i+2]
		wantError := "not readable as text"
		if path == "missing.md" {
			wantError = "not a regular file in the default-branch commit"
		}
		if value, present := view["recipe_text"]; !present || value != nil || view["recipe_error"] != wantError {
			t.Errorf("unreadable recipe %s JSON: %v", path, view)
		}
	}
	for _, field := range []string{"recipe_text", "recipe_error"} {
		if _, present := views[len(paths)][field]; present {
			t.Fatalf("review validation gained %s: %s", field, raw)
		}
	}
}
