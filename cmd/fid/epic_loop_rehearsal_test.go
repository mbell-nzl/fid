//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestPreApprovalRehearsalLoopBuildsTwoTasks(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f, state := r.ledger, r.state
	first, second, base := r.fixture.first, r.fixture.second, r.fixture.base
	branch, remote := "epic/"+r.fixture.epic, r.fixture.remote
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = f.workspace, append(r.env, "STUB_DELAY_LANDING_CI=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		for _, path := range agentStderrFiles(t, f.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("loop rehearsal: %v\n%s", err, out)
	}
	if after := string(mustReadCommandFile(t, filepath.Join(f.configHome, "fid/accepted-build.json"))); after != r.acceptance {
		t.Fatal("the loop changed the accepted-build record")
	}
	assertEpicTaskState(t, f.workspace, first, "in_epic")
	secondShown, _ := lifecycleResult(t, f.run("--json", "show", second), "issue.show")
	if secondShown["issue"].(map[string]any)["status"] != "in_epic" || secondShown["approval"] != nil ||
		secondShown["completion"] != nil || secondShown["working"] != nil || secondShown["kept"] != nil {
		t.Fatalf("Standard task did not enter the epic without a person: %v", secondShown)
	}
	receipt := secondShown["epic_merge"].(map[string]any)
	if receipt["attempt"].(map[string]any)["attribution"] != "epic-pre-approval" || receipt["observation"].(map[string]any)["in_epic"] != true {
		t.Fatalf("missing Standard epic receipt: %v", receipt)
	}
	if got := strings.TrimSpace(identityGit(t, remote, "rev-parse", "refs/heads/trunk")); got != base {
		t.Fatalf("default branch moved: %s, started at %s", got, base)
	}
	tip := strings.TrimSpace(identityGit(t, remote, "rev-parse", "refs/heads/"+branch))
	if count := strings.TrimSpace(identityGit(t, remote, "rev-list", "--first-parent", "--count", base+".."+tip)); count != "2" {
		t.Fatalf("epic branch has %s first-parent merges, want 2", count)
	}
	// The first task commits a replacement for the ignored executable in
	// the review worktree. Its real checkout must have displaced the original.
	if got, want := string(mustReadCommandFile(t, filepath.Join(state, "review/build/fid"))), string(mustReadCommandFile(t, filepath.Join(state, "bin/fid"))); got != want {
		t.Fatal("review checkout did not replace the configured executable")
	}
	assertEpicLoopCalls(t, state, first, second, base, branch, r.fixture.run, string(out))
	plan, err := epicwork.LandingPlan(reviewRunOptions(f, r.fixture.epic), r.fixture.run)
	if err != nil || plan.Binding == nil || plan.Binding.Head != tip || !plan.CICurrent || len(plan.MissingChecks) != 0 ||
		len(plan.MissingValidations) != 1 || plan.MissingValidations[0].ID != "V1" {
		t.Fatalf("loop did not collect full evidence for the open landing draft: %+v %v", plan, err)
	}
	if plan.WholeReview == nil || plan.WholeReview.Next != "complete" || len(plan.WholeReview.Records) != 4 {
		t.Fatalf("loop did not record the whole-epic review page: %+v", plan.WholeReview)
	}
	assertLandingReviewSessions(t, r, tip, base)
	if strings.Contains(string(out), "private landing judge") {
		t.Fatal("loop output revealed the whole-epic judge")
	}
	assertLandingRegistrationWait(t, state, tip, base, string(out))
	if len(plan.Records) != 2 || plan.Records[1].CI == nil || plan.Records[1].CI.PR != "https://github.com/example/practice/pull/3" || plan.Records[1].Binding.Head != tip || plan.Records[1].Binding.Base != base {
		t.Fatalf("landing evidence did not come from the retried draft: %+v", plan.Records)
	}
	var draft struct {
		State, HeadRefName, BaseRefName, HeadRefOid string
		IsDraft                                     bool
	}
	if err := json.Unmarshal(mustReadCommandFile(t, filepath.Join(state, "pr-3.json")), &draft); err != nil ||
		!draft.IsDraft || draft.State != "OPEN" || draft.HeadRefName != branch || draft.BaseRefName != "trunk" || draft.HeadRefOid != tip {
		t.Fatalf("landing PR was not left as the exact open draft: %+v %v", draft, err)
	}
}

func assertLandingReviewSessions(t *testing.T, r epicLoopRehearsal, head, base string) {
	t.Helper()
	var roles []string
	sessions := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(r.state, "calls.jsonl")))), "\n") {
		var row struct{ Kind, Role, Head, Base, Session string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Kind != "landing-agent" {
			continue
		}
		if row.Head != head || row.Base != base || row.Session == "" || sessions[row.Session] {
			t.Fatalf("whole-epic review used a different binding or session: %+v", row)
		}
		sessions[row.Session] = true
		roles = append(roles, row.Role)
	}
	if !slices.Equal(roles, []string{"primary", "separate", "judge"}) {
		t.Fatalf("whole-epic review sessions = %v", roles)
	}
	report, _ := lifecycleResult(t, r.ledger.run("--json", "epic", "report", r.fixture.epic), "epic.report")
	reportFact(t, report, "REVIEWER OPINION", "", "Fixture reviewed the combined epic")
	reportFact(t, report, "REVIEWER OPINION", "", "V3", "Needs the installed result")
	reportFact(t, report, "REVIEWS", "", "judge", "sealed", head)
	if strings.Contains(encodeTestJSON(t, report), "private landing judge") {
		t.Fatal("page leaked the judge's verdict")
	}
}

func assertLandingRegistrationWait(t *testing.T, state, head, base, output string) {
	t.Helper()
	if !strings.Contains(output, "epic landing: waiting for draft CI on "+head) {
		t.Fatalf("loop did not wait for landing CI registration:\n%s", output)
	}
	var drafts int
	var pending []string
	for _, raw := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(state, "calls.jsonl")))), "\n") {
		var row struct {
			Kind, Endpoint, Head, Base string
			Number                     int
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Kind {
		case "landing-draft":
			drafts++
		case "landing-ci-unregistered":
			if row.Number != 3 || row.Head != head || row.Base != base {
				t.Fatalf("waited for CI on another draft or endpoints: %+v", row)
			}
			pending = append(pending, row.Endpoint)
		}
	}
	slices.Sort(pending)
	if drafts != 1 || !slices.Equal(pending, []string{"checks", "statuses", "workflow"}) {
		t.Fatalf("wanted one draft and all registration delays, got %d drafts and %v", drafts, pending)
	}
}

func TestPreApprovalRehearsalLoopJudgeHoldsTwice(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = r.ledger.workspace, append(r.env, "STUB_HOLD_TWICE=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "second judge HOLD") || strings.Count(string(out), "epic judge: "+r.fixture.first+": HOLD:") != 2 {
		for _, path := range agentStderrFiles(t, r.ledger.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("loop did not stop after returning once: %v\n%s", err, out)
	}
	var builders, judges int
	for _, line := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(r.state, "calls.jsonl")))), "\n") {
		var row struct{ Kind, Task, Role string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Kind == "merge" || row.Kind == "agent" && row.Task != r.fixture.first {
			t.Fatalf("run advanced after HOLD: %s", line)
		}
		if row.Kind == "agent" && row.Role == "builder" {
			builders++
		}
		if row.Kind == "agent" && row.Role == "judge" {
			judges++
		}
	}
	if builders != 2 || judges != 2 {
		t.Fatalf("builder/judge sessions = %d/%d, want 2/2", builders, judges)
	}
	status, _ := lifecycleResult(t, r.ledger.run("--json", "status"), "project.status")
	if status["epic_run"].(map[string]any)["state"] != "paused" {
		t.Fatalf("second HOLD not durable: %v", status)
	}
	if tip := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/epic/"+r.fixture.epic)); tip != r.fixture.base {
		t.Fatalf("held work reached epic branch: %s", tip)
	}
}

func TestPreApprovalRehearsalLoopJudgeHoldBudgetPerTask(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = r.ledger.workspace, append(r.env, "STUB_HOLD_EACH=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		for _, path := range agentStderrFiles(t, r.ledger.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("one HOLD per task should allow repair and merge: %v\n%s", err, out)
	}
	for _, task := range []string{r.fixture.first, r.fixture.second} {
		if strings.Count(string(out), "epic judge: "+task+": HOLD:") != 1 || strings.Count(string(out), "epic judge: "+task+": MERGE:") != 1 {
			t.Fatalf("task %s did not receive both calls:\n%s", task, out)
		}
		shown, _ := lifecycleResult(t, r.ledger.run("--json", "show", task), "issue.show")
		if shown["issue"].(map[string]any)["status"] != "in_epic" {
			t.Fatalf("repaired task %s did not count: %v", task, shown)
		}
	}
}

// The complete loop must finish a main update after the final task, without
// a third agent session or a direct push to the epic branch.
func TestPreApprovalRehearsalLoopBringsMainIn(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f := r.ledger
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = f.workspace, append(r.env, "STUB_ADVANCE_MAIN=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("loop update rehearsal: %v\n%s", err, out)
	}
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	updates, ok := status["epic_updates"].([]any)
	if !ok || len(updates) != 1 {
		t.Fatalf("loop did not record one clean update: %v\n%s", status, out)
	}
	receipt := updates[0].(map[string]any)
	permit := receipt["attempt"].(map[string]any)["permit"].(map[string]any)
	observed := receipt["observation"].(map[string]any)
	main := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/trunk"))
	tip := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/epic/"+r.fixture.epic))
	if main == r.fixture.base || permit["default"].(map[string]any)["commit"] != main || observed["in_epic"] != true || observed["commit"].(map[string]any)["sha"] != tip {
		t.Fatalf("wrong recorded clean update: %v", receipt)
	}
	if common := strings.TrimSpace(identityGit(t, r.fixture.remote, "merge-base", tip, main)); common != main {
		t.Fatalf("epic tip %s lacks main %s", tip, main)
	}
	if count := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-list", "--first-parent", "--count", r.fixture.base+".."+tip)); count != "3" {
		t.Fatalf("epic branch has %s first-parent commits, want 3", count)
	}
	for _, raw := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(r.state, "calls.jsonl")))), "\n") {
		var row struct{ Kind, Task string }
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(err)
		}
		if row.Kind == "agent" && row.Task != r.fixture.first && row.Task != r.fixture.second {
			t.Fatalf("clean update started an agent: %v", row)
		}
	}
}

func TestPreApprovalRehearsalLoopRestartRefusesReplacedExecutable(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	run := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
		cmd.Dir, cmd.Env = r.ledger.workspace, append(r.env, "STUB_STOP_REVIEW_CHECKOUT=1")
		return cmd.CombinedOutput()
	}
	out, err := run()
	if err == nil || !strings.Contains(string(out), "fixture stopped immediately after review checkout") {
		t.Fatalf("first invocation did not reach the review checkout: %v\n%s", err, out)
	}
	executable := filepath.Join(r.state, "review/build/fid")
	if got, want := string(mustReadCommandFile(t, executable)), string(mustReadCommandFile(t, filepath.Join(r.state, "bin/fid"))); got != want {
		t.Fatal("review checkout did not replace the configured executable")
	}
	calls := filepath.Join(r.state, "calls.jsonl")
	before := string(mustReadCommandFile(t, calls))
	out, err = run()
	if after := string(mustReadCommandFile(t, calls)); after != before {
		t.Fatalf("restart invoked fid or another external command before refusing: %s", strings.TrimPrefix(after, before))
	}
	if err == nil || !strings.Contains(string(out), "LOOP_FID does not match an accepted executable") {
		t.Fatalf("restart did not refuse the replaced executable: %v\n%s", err, out)
	}
	if after := string(mustReadCommandFile(t, filepath.Join(r.ledger.configHome, "fid/accepted-build.json"))); after != r.acceptance {
		t.Fatal("the loop changed the accepted-build record")
	}
}

type epicLoopRehearsal struct {
	ledger            *statusFixture
	fixture           repoLoopFixture
	state, acceptance string
	env               []string
}

func newEpicLoopRehearsal(t *testing.T, policyEdits ...func(string) string) epicLoopRehearsal {
	t.Helper()
	f, epic, first := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml", "protected/**"]`, "", "human:mark", "assured")
	configured := strings.ReplaceAll(string(mustReadCommandFile(t, filepath.Join(f.workspace, ".fid.toml"))), "checks = []", "checks = ['unit']")
	configured = strings.Replace(configured, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1) + "\n[checks.unit]\nrun = ['true']\ntimeout = '1m'\ndefined_by = ['Makefile']\n"
	for _, edit := range policyEdits {
		configured = edit(configured)
	}
	writeBackupTestFile(t, filepath.Join(f.workspace, ".fid.toml"), configured)
	configureEpicTargetMerge(t, f)
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Whole epic check", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "landing-check-validation"), "epic.validation.add")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Use installed work", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "later-landing-validation"), "epic.validation.add")
	secondResult, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Next work", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "next"), "issue.create")
	second := secondResult["issue"].(map[string]any)["id"].(string)
	linkPlanBlocker(t, f, first, second)
	repository := commandRepositoryRoot()
	loopFiles, err := filepath.Glob(filepath.Join(repository, "loops/loop*.py"))
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range loopFiles {
		name := filepath.Base(source)
		raw := mustReadCommandFile(t, source)
		// The running source must be the committed default's copy, even
		// when the launching script is an installed copy outside this repo.
		raw = append(raw, []byte("\nif __name__ == "+fmt.Sprintf("%q", strings.TrimSuffix(name, ".py"))+":\n    print("+fmt.Sprintf("%q", "trusted-module "+name)+", flush=True)\n")...)
		if name == "loop.py" {
			raw = []byte(strings.Replace(string(raw), "if __name__ == \"__main__\":", "if __name__ == \"__main__\":\n    print(\"trusted-runtime loop.py\", flush=True)", 1))
		}
		writeBackupTestFile(t, filepath.Join(f.workspace, "loops", name), string(raw))
	}
	for _, name := range []string{"builder", "reviewer", "judge", "epic-review"} {
		writeBackupTestFile(t, filepath.Join(f.workspace, "loops/prompts", name+".md"), "Trusted "+name+" prompt\n"+string(mustReadCommandFile(t, filepath.Join(repository, "loops/prompts", name+".md"))))
	}
	writeBackupTestFile(t, filepath.Join(f.workspace, "docs/specs/LOOP_CONTRACT.md"), string(mustReadCommandFile(t, filepath.Join(repository, "docs/specs/LOOP_CONTRACT.md"))))
	writeBackupTestFile(t, filepath.Join(f.workspace, "AGENTS.md"), "Trusted instructions\n")
	writeBackupTestFile(t, filepath.Join(f.workspace, ".codex/config.toml"), "model_verbosity = 'low'\n")
	writeBackupTestFile(t, filepath.Join(f.workspace, ".agents/skills/example/SKILL.md"), "Trusted skill\n")
	identityGit(t, f.workspace, "add", ".")
	identityGit(t, f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Trusted loop and instructions")
	base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	remote := privateFixtureOrigin(f.workspace)
	// The remote is a throwaway bare repository. No network or real push
	// is needed to give it the approved starting commit.
	identityGit(t, remote, "fetch", "-q", f.workspace, base+":refs/heads/trunk")
	approval := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approval.err != nil {
		t.Fatalf("pre-approve: %+v", approval)
	}
	run := decodeCanonicalResult(t, approval.stdout)["run"].(map[string]any)
	branch := "epic/" + epic
	// Unlike earlier gate fixtures, the loop must actually create the branch.
	identityGit(t, f.workspace, "update-ref", "-d", "refs/remotes/origin/"+branch)
	state := t.TempDir()
	fixture := repoLoopFixture{repository: repository, remote: remote, epic: epic, first: first, second: second, base: base, run: run["id"].(string)}
	env, acceptance := epicLoopEnvironment(t, f, state, fixture)
	return epicLoopRehearsal{ledger: f, fixture: fixture, state: state, env: env, acceptance: acceptance}
}

func agentStderrFiles(t *testing.T, root string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, ".git/fid-loop/runs/*/agent.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

type repoLoopFixture struct {
	repository, remote, epic, first, second, base, run string
}

func epicLoopEnvironment(t *testing.T, f *statusFixture, state string, fixture repoLoopFixture) ([]string, string) {
	t.Helper()
	bin := filepath.Join(state, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(fixture.repository, "cmd/fid/testdata/epic-loop-stub.py")
	for _, name := range []string{"git", "gh", "agent", "fid", "go", "make", "install", "codex", "claude"} {
		writeDoneExecutable(t, filepath.Join(bin, name), []byte("#!/bin/sh\nexec python3 -E -s "+shellLiteral(stub)+" "+shellLiteral(name)+" \"$@\"\n"))
	}
	// Build one genuine, clean VCS-stamped rehearsal executable in an
	// independent source repository, then accept it for this throwaway
	// ledger before launching the loop. Nothing from the practice epic is
	// compiled or installed by the loop.
	testBinary := buildAcceptedEpicLoopFID(t, fixture.repository, state)

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(state, "backup.git")
	identityGit(t, f.workspace, "init", "--bare", "-q", backup)
	if err := config.SetBackupTarget(filepath.Join(f.configHome, "fid/config.toml"), backup); err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "LOOP_") || strings.HasPrefix(entry, "STUB_") || strings.HasPrefix(entry, "PYTHON")
	})
	// Configure an ignored executable in the review checkout. The first
	// task tracks a different executable there, which git checkout replaces.
	// All loop calls and agent exports must continue using the accepted bytes.
	review := filepath.Join(state, "review")
	identityGit(t, f.workspace, "worktree", "add", "--detach", review, fixture.base)
	exclude := filepath.Join(f.workspace, ".git/info/exclude")
	writeBackupTestFile(t, exclude, "/build/fid\n")
	if err := os.Mkdir(filepath.Join(review, "build"), 0o700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(review, "build/fid")
	writeDoneExecutable(t, executable, mustReadCommandFile(t, testBinary))
	if got := strings.TrimSpace(identityGit(t, review, "status", "--porcelain")); got != "" {
		t.Fatalf("review fixture is dirty: %s", got)
	}
	// Retain relative-path coverage from the original rehearsal.
	accepted, err := filepath.Rel(f.workspace, executable)
	if err != nil {
		t.Fatal(err)
	}
	env = append(env,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"XDG_CONFIG_HOME="+f.configHome, "XDG_CACHE_HOME="+filepath.Join(state, "cache"),
		"GIT_ALLOW_PROTOCOL=file", "GIT_AUTHOR_NAME=fid test", "GIT_AUTHOR_EMAIL=fid@example.test",
		"GIT_COMMITTER_NAME=fid test", "GIT_COMMITTER_EMAIL=fid@example.test",
		"LOOP_FID="+accepted, "LOOP_REVIEW_WORKTREE="+review, "LOOP_GH_REPO=example/practice", "LOOP_EPIC="+fixture.epic,
		"LOOP_DISK_SPACE=[{\"path\":\".\",\"warn_gib\":0,\"stop_gib\":0}]",
		"LOOP_BUILDER_COMMAND="+filepath.Join(bin, "agent"), "LOOP_REVIEWER_COMMAND="+filepath.Join(bin, "agent"), "LOOP_JUDGE_COMMAND="+filepath.Join(bin, "agent"),
		"LOOP_BUILDER_USAGE=none", "LOOP_REVIEWER_USAGE=none", "LOOP_JUDGE_USAGE=none",
		"STUB_STATE="+state, "STUB_REMOTE="+fixture.remote, "STUB_WORKSPACE="+f.workspace,
		"STUB_EPIC="+fixture.epic, "STUB_FIRST="+fixture.first, "STUB_SECOND="+fixture.second,
		"STUB_BASE="+fixture.base, "STUB_RUN="+fixture.run, "STUB_GIT="+git,
		"STUB_FID="+testBinary)
	install := exec.CommandContext(t.Context(), testBinary, "--json", "maintenance", "accept-build", "--protect", f.workspace)
	install.Dir, install.Env = state, env
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("accept rehearsal executable: %v\n%s", err, out)
	}
	return append(env, "STUB_FID_TRACE=1"), string(mustReadCommandFile(t, filepath.Join(f.configHome, "fid/accepted-build.json")))
}

func buildAcceptedEpicLoopFID(t *testing.T, repository, state string) string {
	t.Helper()
	source := gittest.NewWorkspace(t)
	for _, name := range []string{"cmd", "internal", "migrations"} {
		if err := os.CopyFS(filepath.Join(source, name), os.DirFS(filepath.Join(repository, name))); err != nil {
			t.Fatal(err)
		}
	}
	// Put the observation hook in the accepted executable itself so every
	// invocation's bytes can be verified against the real installation record.
	writeBackupTestFile(t, filepath.Join(source, "cmd/fid/rehearsal_trace.go"),
		string(mustReadCommandFile(t, filepath.Join(repository, "cmd/fid/testdata/epic-loop-fid-trace.go"))))
	for _, name := range []string{"go.mod", "go.sum"} {
		writeBackupTestFile(t, filepath.Join(source, name), string(mustReadCommandFile(t, filepath.Join(repository, name))))
	}
	identityGit(t, source, "add", "-A")
	identityGit(t, source, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Accept rehearsal build")
	binary := filepath.Join(state, "installed-fid")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-tags", "fid_epic_rehearsal", "-trimpath", "-buildvcs=true", "-o", binary, "./cmd/fid")
	cmd.Dir = source
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build rehearsal executable: %v\n%s", err, out)
	}
	return binary
}

func shellLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func assertEpicLoopCalls(t *testing.T, state, first, second, base, branch, runID, output string) {
	t.Helper()
	for _, marker := range []string{"trusted-runtime loop.py", "trusted-module loop_merge.py", "trusted-module loop_disk.py", "trusted-module loop_epic.py"} {
		if !strings.Contains(output, marker) {
			t.Errorf("loop did not execute the default branch's %s:\n%s", marker, output)
		}
	}
	var builders, merges []string
	var roles []string
	var created int
	var fidCalls []string
	var reviewedHandoff string
	raw := mustReadCommandFile(t, filepath.Join(state, "calls.jsonl"))
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var row struct {
			Kind, Task, Role, Base, Branch string
			HandoffID                      string `json:"handoff_id"`
			Args                           []string
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Kind {
		case "fid":
			if len(row.Args) < 2 || row.Args[0] != "--json" {
				t.Fatalf("unexpected accepted fid invocation: %v", row.Args)
			}
			command := row.Args[1]
			if command == "merge" || command == "review" {
				command += " " + row.Args[2]
			}
			if command == "review record" {
				i := slices.Index(row.Args, "--handoff")
				if i < 0 || i+1 >= len(row.Args) || row.Args[i+1] != reviewedHandoff || reviewedHandoff == "" {
					t.Errorf("review recorder did not name the hand-off the agent reviewed: %v", row.Args)
				}
			}
			if command == "handoff" {
				i := slices.Index(row.Args, "--run-id")
				if i < 0 || i+1 >= len(row.Args) || row.Args[i+1] != runID {
					t.Errorf("hand-off did not name the selected run: %v", row.Args)
				}
			}
			fidCalls = append(fidCalls, command)
		case "create-branch":
			created++
			if row.Base != base || row.Branch != branch {
				t.Errorf("created branch %s at %s, want %s at %s", row.Branch, row.Base, branch, base)
			}
		case "agent":
			reviewedHandoff = row.HandoffID
			roles = append(roles, row.Task+":"+row.Role)
			if row.Role == "builder" {
				builders = append(builders, row.Task)
				if row.Task == first && row.Base != base {
					t.Errorf("first builder started at %s, want %s", row.Base, base)
				}
			}
		case "merge":
			merges = append(merges, row.Task)
			if row.Branch != branch {
				t.Errorf("merge targeted %s, want %s", row.Branch, branch)
			}
		case "forbidden":
			t.Errorf("loop ran an unaccepted executable or installation: %v", row.Args)
		}
	}
	for _, task := range []string{first, second} {
		if !strings.Contains(output, "epic judge: "+task+": MERGE: The fixture found sufficient evidence.") {
			t.Errorf("judge call for %s was not shown at once", task)
		}
	}
	if created != 1 {
		t.Errorf("created epic branch %d times, want one", created)
	}
	for command, count := range map[string]int{"start": 2, "check": 2, "handoff": 2, "review record": 5, "merge epic-record": 2, "merge epic-observe": 2} {
		got := 0
		for _, called := range fidCalls {
			if called == command {
				got++
			}
		}
		if got != count {
			t.Errorf("accepted executable ran %s %d times, want %d", command, got, count)
		}
	}
	if !slices.Equal(builders, []string{first, second}) || !slices.Equal(merges, builders) {
		t.Errorf("builders %v, merges %v, want both tasks once in order", builders, merges)
	}
	wantRoles := []string{first + ":builder", first + ":primary", first + ":separate", first + ":judge", second + ":builder", second + ":primary", second + ":judge"}
	if !slices.Equal(roles, wantRoles) {
		t.Errorf("sessions %v, want %v", roles, wantRoles)
	}
}
