//go:build fid_epic_rehearsal

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

// PDN-adbd11 applies the same landing rules to every recorded version,
// regardless of when it was checked or handed off and whether it was replaced.
func TestPreApprovalRehearsalEpicHistoryRecordedVersions(t *testing.T) {
	t.Parallel()
	for _, record := range []string{"check", "hand-off"} {
		for _, phase := range []historicalPhase{
			{name: "before run", beforeRun: true},
			{name: "during run"},
			{name: "earlier run", beforeRun: true, earlierRun: true},
			{name: "before run replaced", beforeRun: true, superseded: true},
			{name: "during run replaced", superseded: true},
			{name: "earlier run replaced", beforeRun: true, earlierRun: true, superseded: true},
		} {
			t.Run(record+"/"+phase.name, func(t *testing.T) {
				t.Parallel()
				m, version, main := historicalVersionFixture(t, record, phase, "")
				testHistoricalVersionLandings(t, m, version, main, record, phase.beforeRun)
			})
		}
	}
}

const historicalPR = "https://github.com/example/practice/pull/63"

type historicalPhase struct {
	name                              string
	beforeRun, earlierRun, superseded bool
}

type historicalVersion struct {
	task, firstChange, head, empty, merge string
}

// The old version contains a transient single-commit change and a net
// change that no individual commit supplies. It also has an empty commit
// and an intermediate merge, so provenance can be tested independently.
func historicalVersionWork(t *testing.T, f *statusFixture, task string, keepFirst bool) historicalVersion {
	t.Helper()
	version := historicalVersion{task: task}
	runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Empty task commit")
	version.empty = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	version.firstChange = reportCommit(t, f, "transient.md")
	side := practiceHistoryCommit(t, &epicPermitFixture{f: f}, version.firstChange+"^{tree}", "Side commit", version.firstChange)
	runGitForTest(t, f.workspace, "merge", "--no-ff", "-m", "Intermediate task merge", side)
	version.merge = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	if !keepFirst {
		runGitForTest(t, f.workspace, "rm", "transient.md")
	}
	reportCommit(t, f, "work.md", "temporary.md")
	runGitForTest(t, f.workspace, "rm", "temporary.md")
	runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Remove temporary file")
	version.head = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	return version
}

func historicalVersionFixture(t *testing.T, record string, phase historicalPhase, preexisting string) (*epicPermitFixture, historicalVersion, string) {
	t.Helper()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	path := filepath.Join(f.workspace, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A hand-off needs no check at its routine lane. This isolates its
	// history evidence from checks of the same commit. The second task
	// always has real checks and reviews qualifying it for permission.
	configured := strings.Replace(string(raw), "[lanes.assured]\nchecks = []", "[lanes.assured]\nchecks = ['unit']", 1)
	if record != "hand-off" {
		configured = strings.Replace(configured, "[lanes.routine]\nchecks = []", "[lanes.routine]\nchecks = ['unit']", 1)
	}
	configured = strings.Replace(configured, "test_adequacy = []", "test_adequacy = ['**/*.go']", 1)
	writeBackupTestFile(t, path, configured+"\n[checks.unit]\nrun = ['true']\ntimeout = '1m'\ndefined_by = ['Makefile']\n")
	configureEpicTargetMerge(t, f)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Second work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "second-task"), "issue.create")
	secondTask := created["issue"].(map[string]any)["id"].(string)
	base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
	var run map[string]any
	if phase.beforeRun && !phase.earlierRun {
		approveTestEpic(t, f, epic)
	} else {
		run = approveWithdrawalTestRun(t, f, epic)
	}
	hold := reportStart(t, f, epic, task)
	version := historicalVersionWork(t, f, task, record == "check and hand-off")
	pr := &github.PullRequest{Number: 63, URL: historicalPR, State: "OPEN", HeadSHA: version.head, BaseSHA: base, BaseRef: "epic/" + epic}
	if record == "check and hand-off" {
		recordHistoricalVersion(t, f, "check", hold, "agent:builder", "original-check", pr, !phase.beforeRun || phase.earlierRun)
		recordHistoricalVersion(t, f, "hand-off", hold, "agent:builder", "original", pr, !phase.beforeRun || phase.earlierRun)
	} else {
		recordHistoricalVersion(t, f, record, hold, "agent:builder", "original", pr, !phase.beforeRun || phase.earlierRun)
	}
	if phase.superseded && record == "hand-off" {
		lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "replace", "agent:reviewer", task), "review.record")
	}
	if phase.beforeRun {
		earlierID := ""
		if phase.earlierRun {
			earlierID = run["id"].(string)
			withdrawTestRun(t, f, epic)
		}
		// Leave the old task branch at its earlier base while main moves.
		// The net old checked comparison starts before the run base.
		switch preexisting {
		case "first":
			base = version.firstChange
		case "head":
			base = version.head
		}
		identityGit(t, f.workspace, "checkout", "--detach", base)
		base = reportCommit(t, f, "before-run.md")
		identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
		run = approveWithdrawalTestRun(t, f, epic)
		if run["id"] == earlierID {
			t.Fatal("new run reused the previous run's identity")
		}
	}
	branch := "epic/" + epic
	original := &epicPermitFixture{f: f, epic: epic, task: task, facts: doneeval.GitHubFacts{PR: pr},
		options: mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop", Clock: f.clock},
		request: mergework.EpicMergeRequest{PR: pr.URL, Head: version.head, Base: base, Target: epicrecord.TaskTarget{RunID: run["id"].(string), Branch: branch}},
		tree:    strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", version.head+"^{tree}"))}
	original.remote = original.greenResponses(t)
	if phase.superseded {
		// The replacement has a distinct branch and no change in common
		// with the recorded version. It cannot supply the missing evidence.
		taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--model", "codex/gpt-6.1-sol", "--reason", "Replace the historical task version"), "task.takeover")
		identityGit(t, f.workspace, "checkout", "--detach", base)
		replacement := reportCommit(t, f, "replacement.md")
		nextPR := &github.PullRequest{Number: 65, URL: "https://github.com/example/practice/pull/65", State: "OPEN", HeadSHA: replacement, BaseSHA: base, BaseRef: branch}
		replacementHold := taken["hold_id"].(string)
		if record == "check" {
			recordHistoricalVersion(t, f, "check", replacementHold, "human:mark", "replacement-check", nextPR, true)
		}
		recordHistoricalVersion(t, f, "hand-off", replacementHold, "human:mark", "replacement", nextPR, true)
		original.remote["pr/65"] = map[string]any{"number": 65, "url": nextPR.URL, "state": "OPEN", "mergedAt": nil, "mergeCommit": nil, "headRefOid": replacement, "headRefName": "replacement", "baseRefName": branch, "baseRefOid": base, "isCrossRepository": false, "isDraft": false, "body": "Replacement work"}
	}
	m := secondEpicMergeFixture(t, original, secondTask, base, true)
	if phase.superseded {
		m.remote["pr/65"] = original.remote["pr/65"]
	}
	identityGit(t, f.workspace, "checkout", "--detach", base)
	main := reportCommit(t, f, "independent.md")
	setHistoricalMain(t, m, main)
	return m, version, main
}

func recordHistoricalVersion(t *testing.T, f *statusFixture, record, hold, actor, key string, pr *github.PullRequest, inRun bool) {
	t.Helper()
	if record == "check" {
		lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", actor, "--idempotency-key", key), "check.execute")
		return
	}
	args := []string{"--json", "handoff", "--hold", hold, "--actor", actor, "--idempotency-key", key, "--pr", pr.URL}
	if inRun {
		lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, doneeval.GitHubFacts{PR: pr}, nil), args...), "task.handoff")
	} else {
		lifecycleResult(t, f.run(args...), "task.handoff")
	}
}

func setHistoricalMain(t *testing.T, m *epicPermitFixture, commit string) {
	t.Helper()
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
	m.greenDefault(t, commit)
}

func testHistoricalVersionLandings(t *testing.T, m *epicPermitFixture, version historicalVersion, main, record string, beforeRun bool) {
	t.Helper()
	ctx := context.Background()
	root := m.f.workspace
	// The other task's fully qualified permit must be available with the
	// original branch still open and independent main work present.
	if err := mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
		t.Fatalf("independent main advance refused: %v", err)
	}
	permit := m.permit(t)
	for _, scenario := range []struct {
		name, source string
	}{
		{"exact head", version.head},
		{"exact intermediate commit", version.firstChange},
		{"exact intermediate merge", version.merge},
		{"exact empty commit", version.empty},
		{"source single commit", version.firstChange},
		{"source intermediate merge", version.merge},
		{"source empty commit", version.empty},
		{"single commit replay", version.firstChange},
		{"whole comparison with extra work", version.head},
	} {
		// Cases share a repository, resetting the branch before each replay.
		t.Run(scenario.name, func(t *testing.T) { //nolint:paralleltest // Shared branch refs and ledger.
			identityGit(t, root, "checkout", "--detach", main)
			var candidate, expected string
			switch {
			case strings.HasPrefix(scenario.name, "exact"):
				candidate = practiceHistoryCommit(t, m, main+"^{tree}", "Task reached main through second parent", main, scenario.source)
				expected = scenario.source
				if scenario.name != "exact head" {
					// The earliest task commit is reachable through
					// each intermediate commit, and must be named first.
					expected = version.empty
				}
			case strings.HasPrefix(scenario.name, "source"):
				candidate = practiceHistoryCommit(t, m, main+"^{tree}", fmt.Sprintf("Edited copy\n\n(cherry picked from commit %s)", scenario.source), main)
				expected = candidate
			case scenario.name == "single commit replay":
				runGitForTest(t, root, "-c", "commit.gpgsign=false", "cherry-pick", scenario.source)
				candidate = strings.TrimSpace(identityGit(t, root, "rev-parse", "HEAD"))
				expected = candidate
			default:
				runGitForTest(t, root, "merge", "--squash", version.head)
				writeBackupTestFile(t, filepath.Join(root, "release-notes.md"), "Independent release notes\n")
				runGitForTest(t, root, "add", "release-notes.md")
				runGitForTest(t, root, "-c", "commit.gpgsign=false", "commit", "-m", "Squash recorded net change with notes")
				candidate = strings.TrimSpace(identityGit(t, root, "rev-parse", "HEAD"))
				expected = candidate
			}
			setHistoricalMain(t, m, candidate)
			t.Cleanup(func() { setHistoricalMain(t, m, main) })
			want := []string{version.task, expected}
			if strings.HasPrefix(scenario.name, "source") {
				want = append(want, scenario.source, "named as a cherry-pick source")
			}
			if scenario.name == "exact head" && record == "check" {
				want = append(want, "checked commit")
			}
			assertHistoricalLandingRefused(t, m, permit, want...)
		})
	}
	if record == "hand-off" {
		testHistoricalPRLandings(t, m, permit, main, version.task, beforeRun)
	}
}

func testHistoricalPRLandings(t *testing.T, m *epicPermitFixture, permit mergework.EpicMergePermit, main, task string, beforeRun bool) {
	t.Helper()
	pr := m.remote["pr/63"].(map[string]any)
	branch := m.request.Target.Branch
	if beforeRun {
		pr["baseRefName"] = "unrelated"
		if err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
			t.Fatalf("earlier open PR on another branch was refused: %v", err)
		}
		pr["baseRefName"] = branch
	}
	t.Run("known PR retargeted", func(t *testing.T) { //nolint:paralleltest // Shared GitHub response.
		pr["baseRefName"] = "trunk"
		t.Cleanup(func() { pr["baseRefName"] = branch })
		assertHistoricalLandingRefused(t, m, permit, task, historicalPR, "base-branch mismatch", "got trunk")
	})
	t.Run("known PR merged", func(t *testing.T) { //nolint:paralleltest // Shared GitHub response and refs.
		// The PR's changed version has no matching recorded delta or
		// source marker. Only GitHub's PR identity proves it reached main.
		identityGit(t, m.f.workspace, "checkout", "--detach", main)
		candidate := reportCommit(t, m.f, "edited-pr.md")
		updated := practiceHistoryCommit(t, m, candidate+"^{tree}", "Updated PR version", main)
		oldHead, oldBase := pr["headRefOid"], pr["baseRefOid"]
		pr["headRefOid"], pr["baseRefOid"] = updated, main
		pr["state"], pr["baseRefName"], pr["mergedAt"], pr["mergeCommit"] = "MERGED", "trunk", "2026-12-30T10:00:00Z", map[string]any{"oid": candidate}
		setHistoricalMain(t, m, candidate)
		t.Cleanup(func() {
			pr["headRefOid"], pr["baseRefOid"] = oldHead, oldBase
			pr["state"], pr["baseRefName"], pr["mergedAt"], pr["mergeCommit"] = "OPEN", branch, nil, nil
			setHistoricalMain(t, m, main)
		})
		assertHistoricalLandingRefused(t, m, permit, task, historicalPR, candidate, "merged as unaccounted commit")
	})
}

func assertHistoricalLandingRefused(t *testing.T, m *epicPermitFixture, permit mergework.EpicMergePermit, want ...string) {
	t.Helper()
	ctx := context.Background()
	before := startEventCount(t, m.f.workspace)
	assertRefusal := func(gate string, err error) {
		t.Helper()
		for _, fragment := range want {
			if err == nil || !strings.Contains(err.Error(), fragment) {
				t.Errorf("%s allowed historical work or omitted %q: %v", gate, fragment, err)
			}
		}
	}
	assertRefusal("run", mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)))
	fresh, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	assertRefusal("permit", err)
	if err == nil {
		permit = fresh
	}
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
	assertRefusal("attempt", err)
	if attempt.ID != "" || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("historical work allowed attempt %s to be written", attempt.ID)
	}
}

// A task can have history on main before its epic starts. Reapplying
// that work during the run does not make it an early landing.
func TestPreApprovalRehearsalEpicHistoryPreexistingRecordedVersions(t *testing.T) {
	t.Parallel()
	for _, record := range []string{"check", "hand-off"} {
		for _, preexisting := range []string{"first", "head"} {
			t.Run(record+"/"+preexisting, func(t *testing.T) {
				t.Parallel()
				m, version, main := historicalVersionFixture(t, record, historicalPhase{beforeRun: true}, preexisting)
				root := m.f.workspace
				identityGit(t, root, "checkout", "--detach", main)
				source := version.firstChange
				if preexisting == "first" {
					// Only this intermediate task commit reached main
					// before approval. The remaining task change is still
					// absent, and could land later.
					runGitForTest(t, root, "-c", "commit.gpgsign=false", "revert", "--no-edit", source)
					runGitForTest(t, root, "-c", "commit.gpgsign=false", "cherry-pick", "-x", source)
				} else {
					source = version.head
					runGitForTest(t, root, "rm", "work.md")
					runGitForTest(t, root, "-c", "commit.gpgsign=false", "commit", "-m", "Remove pre-run work")
					reportCommit(t, m.f, "work.md")
					runGitForTest(t, root, "-c", "commit.gpgsign=false", "commit", "--amend", "-m", fmt.Sprintf("Restore pre-run work\n\n(cherry picked from commit %s)", source))
				}
				tip := strings.TrimSpace(identityGit(t, root, "rev-parse", "HEAD"))
				setHistoricalMain(t, m, tip)
				before := startEventCount(t, root)
				err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
				if err != nil {
					t.Fatalf("preexisting task commit %s attributed to run: %v", source, err)
				}
				m.permit(t)
				if startEventCount(t, root) != before {
					t.Fatal("history observation changed the ledger")
				}
			})
		}
	}
}

// A hand-off and a check at the same SHA do not necessarily supply the
// same comparison. A pre-run hand-off can include a prefix already on
// main by the start of the run. The check's recovered base excludes it.
func TestPreApprovalRehearsalEpicHistoryCheckedAndHandedOffVersion(t *testing.T) {
	t.Parallel()
	m, version, main := historicalVersionFixture(t, "check and hand-off", historicalPhase{beforeRun: true}, "first")
	root := m.f.workspace
	identityGit(t, root, "checkout", "--detach", main)
	writeBackupTestFile(t, filepath.Join(root, "transient.md"), "Independent edit to the prefix already on main\n")
	runGitForTest(t, root, "add", "transient.md")
	runGitForTest(t, root, "-c", "commit.gpgsign=false", "commit", "-m", "Edit pre-run prefix")
	independent := strings.TrimSpace(identityGit(t, root, "rev-parse", "HEAD"))
	setHistoricalMain(t, m, independent)
	permit := m.permit(t)
	// The net remaining change contains work.md but not temporary.md,
	// and omits the prefix that has since been edited independently.
	tip := reportCommit(t, m.f, "work.md")
	setHistoricalMain(t, m, tip)
	assertHistoricalLandingRefused(t, m, permit, version.task, version.head, tip)
}

func TestPreApprovalRehearsalEpicHistoryOtherPlanRecords(t *testing.T) {
	t.Parallel()
	m, _, main := historicalVersionFixture(t, "check", historicalPhase{}, "")
	outside := *m.f
	outside.workspace = gittest.AddWorktree(t, m.f.workspace)
	identityGit(t, outside.workspace, "checkout", "--detach", main)
	created, _ := lifecycleResult(t, outside.run("--json", "issue", "create", "--kind", "task", "--title", "Outside plan", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "outside-task"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	taken, _ := lifecycleResult(t, outside.run("--json", "takeover", task, "--actor", "human:mark", "--model", "codex/gpt-6.1-sol", "--reason", "Work outside the approved epic"), "task.takeover")
	hold := taken["hold_id"].(string)
	lifecycleResult(t, outside.run("--json", "start", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "outside-start"), "task.start")
	head := reportCommit(t, &outside, "outside.md")
	lifecycleResult(t, outside.run("--json", "check", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "outside-check"), "check.execute")
	lifecycleResult(t, outside.run("--json", "handoff", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "outside-handoff", "--pr", "https://github.com/example/practice/pull/70"), "task.handoff")
	setHistoricalMain(t, m, head)
	before := startEventCount(t, m.f.workspace)
	err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
	if err != nil {
		t.Fatalf("outside task %s reached main and stopped this run: %v", task, err)
	}
	m.permit(t)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("history observation changed the ledger")
	}
}

func TestPreApprovalRehearsalUnavailableHistoricalPRAncestryDoesNotStopRun(t *testing.T) {
	t.Parallel()
	m, version, main := historicalVersionFixture(t, "hand-off", historicalPhase{beforeRun: true}, "head")
	pr := m.remote["pr/63"].(map[string]any)
	pr["state"], pr["baseRefName"], pr["mergedAt"], pr["mergeCommit"] = "MERGED", "trunk", "2026-12-30T10:00:00Z", map[string]any{"oid": version.head}
	verify := func(runner github.Runner) error {
		return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, runner)
	}
	if err := verify(m.runner(t)); err != nil {
		t.Fatalf("known PR merged before the run refused: %v", err)
	}
	objects := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "--path-format=absolute", "--git-path", "objects"))
	path := filepath.Join(objects, version.head[:2], version.head[2:])
	object, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	runner := m.runner(t)
	removed := false
	unavailable := func(ctx context.Context, args, env []string) github.Result {
		response := runner(ctx, args, env)
		if !removed && len(args) > 2 && args[0] == "pr" && args[1] == "view" && args[2] == "63" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			removed = true
		}
		return response
	}
	before := startEventCount(t, m.f.workspace)
	refused := verify(unavailable)
	if !removed || refused == nil || !strings.Contains(refused.Error(), "cannot establish ancestry") {
		t.Fatalf("expected refusal with unavailable historical PR ancestry: %v", refused)
	}
	if err := os.WriteFile(path, object, 0444); err != nil {
		t.Fatal(err)
	}
	if err := verify(m.runner(t)); err != nil {
		t.Fatalf("restored pre-run history should resume verification: %v", err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("unavailable Git history was recorded as a history violation")
	}
	assertRunCurrent(t, m)

	unrelated := practiceHistoryCommit(t, m, version.head+"^{tree}", "Unrelated PR merge history")
	pr["mergeCommit"] = map[string]any{"oid": unrelated}
	newer := practiceHistoryCommit(t, m, main+"^{tree}", "Independent default advance", main)
	fetched := false
	duringFetch := func(ctx context.Context, args, env []string) github.Result {
		response := runner(ctx, args, env)
		if !fetched && len(args) > 2 && args[0] == "pr" && args[1] == "view" && args[2] == "63" {
			setHistoricalMain(t, m, newer)
			fetched = true
		}
		return response
	}
	if err := verify(duringFetch); !fetched || err == nil || !strings.Contains(err.Error(), "merged as unaccounted commit") {
		t.Fatalf("unrelated earlier PR ancestry escaped detection: %v, fetched=%v", err, fetched)
	}
	assertRunStopped(t, m, historicalPR, unrelated, "withdraw")
}
