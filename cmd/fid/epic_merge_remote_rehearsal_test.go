//go:build fid_epic_rehearsal

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
)

const practiceRepo = "example/practice"
const practiceRunURL = "https://github.com/example/practice/actions/runs/23"
const practiceAttemptJobs = "actions/runs/23/attempts/1/jobs?per_page=100"
const practiceArtifacts = "actions/runs/23/artifacts?per_page=100"
const practiceZip = "actions/artifacts/45/zip"
const practiceTestedCommit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func (m *epicPermitFixture) greenResponses(t *testing.T) map[string]any {
	t.Helper()
	pr := m.facts.PR
	head, base, branch := pr.HeadSHA, pr.BaseSHA, pr.BaseRef
	workflow := map[string]any{"id": 23, "run_attempt": 1, "workflow_id": 8, "name": "ci", "path": ".github/workflows/ci.yml", "event": "pull_request", "head_sha": head, "head_branch": "task", "status": "completed", "conclusion": "success", "html_url": practiceRunURL,
		"pull_requests": []any{map[string]any{"number": pr.Number, "head": map[string]any{"ref": "task", "sha": head}, "base": map[string]any{"ref": branch, "sha": base}}}}
	const started = "2026-12-25T10:00:00Z"
	const finished = "2026-12-25T10:10:00Z"
	var runs, jobs, required []map[string]any
	// The six names come from the committed protection recipe, independently
	// of the adapter's requirement list.
	for i, name := range []string{"checks", "tests (0)", "tests (1)", "tests (2)", "tests (3)", "quality"} {
		id := 100 + i
		runs = append(runs, map[string]any{"id": id, "name": name, "head_sha": head, "status": "completed", "conclusion": "success", "completed_at": finished, "app": map[string]any{"id": 15368}})
		jobs = append(jobs, map[string]any{"id": 200 + i, "run_id": 23, "name": name, "head_sha": head, "status": "completed", "conclusion": "success", "check_run_url": fmt.Sprintf("https://api.github.com/repos/%s/check-runs/%d", practiceRepo, id), "started_at": started, "completed_at": finished})
		required = append(required, map[string]any{"context": name, "integration_id": 15368})
	}
	return map[string]any{
		"pr":                  map[string]any{"number": pr.Number, "url": pr.URL, "state": "OPEN", "mergedAt": nil, "mergeCommit": nil, "headRefOid": head, "headRefName": "task", "baseRefName": branch, "baseRefOid": base, "isCrossRepository": false, "isDraft": false, "body": pr.Body},
		"":                    map[string]any{"full_name": practiceRepo, "default_branch": "trunk"},
		"git/ref/heads/trunk": practiceBranchRef("trunk", base),
		"git/ref/heads/" + url.PathEscape(branch):                                               practiceBranchRef(branch, base),
		"rules/branches/trunk?per_page=100":                                                     practiceRules(1, required),
		"rules/branches/" + url.PathEscape(branch) + "?per_page=100":                            practiceRules(2, required),
		"rulesets/1?includes_parents=true":                                                      practiceRuleset(1),
		"rulesets/2?includes_parents=true":                                                      practiceRuleset(2),
		"actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push":        map[string]any{"total_count": 1, "runs": []github.WorkflowRun{{ID: 1, Attempt: 1, WorkflowID: 8, Name: "ci", Path: ".github/workflows/ci.yml", Event: "push", HeadSHA: base, HeadBranch: "trunk", Status: "completed", Conclusion: "success", URL: "https://github.com/example/practice/actions/runs/1"}}},
		"commits/" + head + "/check-runs?filter=all&per_page=100":                               practiceCollection("check_runs", runs),
		"commits/" + head + "/status?per_page=100":                                              []any{map[string]any{"sha": head, "total_count": 0, "statuses": []any{}}},
		"actions/runs?head_sha=" + head + "&per_page=100&page=1&branch=task&event=pull_request": map[string]any{"total_count": 1, "runs": []any{workflow}},
		"actions/runs/23":                     workflow,
		practiceAttemptJobs:                   practiceCollection("jobs", jobs),
		practiceArtifacts:                     practiceCollection("artifacts", []map[string]any{{"id": 45, "name": "ci-tree-" + m.tree, "expired": false, "created_at": "2026-12-25T10:09:59Z"}}),
		practiceZip:                           practiceTreeZip(t, m.tree, practiceTestedCommit, practiceRunURL),
		"git/commits/" + practiceTestedCommit: map[string]any{"sha": practiceTestedCommit, "tree": m.tree, "parents": []string{base, head}},
	}
}

func practiceBranchRef(branch, sha string) map[string]any {
	return map[string]any{"ref": "refs/heads/" + branch, "object": map[string]any{"type": "commit", "sha": sha}}
}

func practiceRules(id int, required []map[string]any) []any {
	checks := make([]map[string]any, len(required))
	for i, check := range required {
		checks[i] = maps.Clone(check)
	}
	return []any{[]map[string]any{{"type": "pull_request", "ruleset_id": id}, {"type": "non_fast_forward", "ruleset_id": id}, {"type": "deletion", "ruleset_id": id}, {"type": "required_status_checks", "ruleset_id": id, "parameters": map[string]any{"strict_required_status_checks_policy": true, "required_status_checks": checks}}}}
}

func practiceRuleset(id int) map[string]any {
	return map[string]any{"id": id, "target": "branch", "enforcement": "active", "bypass_actors": []any{}}
}

func practiceCollection(field string, items []map[string]any) []any {
	return []any{map[string]any{"total_count": len(items), field: items}}
}

func practiceTreeZip(t *testing.T, tree, commit, run string) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	file, err := archive.Create("ci-tree.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(file).Encode(map[string]string{"tree": tree, "commit": commit, "run": run}); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func (m *epicPermitFixture) runner(t *testing.T) github.Runner {
	t.Helper()
	return func(_ context.Context, args, _ []string) github.Result {
		key := "pr"
		if len(args) > 5 && args[0] == "api" && args[4] == "GET" {
			var ok bool
			key, ok = strings.CutPrefix(args[5], "repos/"+practiceRepo)
			if !ok {
				t.Fatalf("request to another repository: %v", args)
			}
			key = strings.TrimPrefix(key, "/")
		} else {
			if len(args) != 7 || args[0] != "pr" || args[1] != "view" || args[3] != "--repo" || args[4] != practiceRepo || args[5] != "--json" {
				t.Fatalf("unexpected GitHub request: %v", args)
			}
			if args[2] != fmt.Sprint(m.facts.PR.Number) {
				key = "pr/" + args[2]
			}
		}
		response, ok := m.remote[key]
		if !ok {
			t.Fatalf("unexpected GitHub request: %v", args)
		}
		if key == "pr" || strings.HasPrefix(key, "pr/") {
			// gh pr view --json returns only the fields named by the caller.
			fields := response.(map[string]any)
			selected := make(map[string]any)
			for _, name := range strings.Split(args[6], ",") {
				value, ok := fields[name]
				if !ok {
					t.Fatalf("unexpected PR field requested: %s", name)
				}
				selected[name] = value
			}
			response = selected
		}
		if strings.HasPrefix(key, "git/commits/") {
			// GitHub returns parent objects, not a list of SHAs. Only the
			// requested projection makes this fixture's flattened response valid.
			const projection = "{sha, tree: .tree.sha, parents: [.parents[].sha]}"
			if len(args) != 8 || args[6] != "--jq" || args[7] != projection {
				t.Fatalf("tested commit request must project SHA, tree and parents: %v", args)
			}
		}
		if data, ok := response.([]byte); ok {
			return github.Result{Stdout: data}
		}
		data, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		return github.Result{Stdout: data}
	}
}

func TestPreApprovalRehearsalEpicMergeRechecksGitHub(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	for _, tc := range []struct {
		name, want string
		change     func(*testing.T, *epicPermitFixture)
	}{
		{"head", "head or base", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["pr"].(map[string]any)["headRefOid"] = m.request.Base
		}},
		{"base", "head or base", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["pr"].(map[string]any)["baseRefOid"] = m.request.Head
		}},
		{"retargeted to default", "branch mismatch", func(_ *testing.T, m *epicPermitFixture) { m.remote["pr"].(map[string]any)["baseRefName"] = "trunk" }},
		{"changed PR number", "inconsistent PR identity", func(_ *testing.T, m *epicPermitFixture) { m.remote["pr"].(map[string]any)["number"] = 64 }},
		{"draft", "open, ready", func(_ *testing.T, m *epicPermitFixture) { m.remote["pr"].(map[string]any)["isDraft"] = true }},
		{"closed", "open, ready", func(_ *testing.T, m *epicPermitFixture) { m.remote["pr"].(map[string]any)["state"] = "CLOSED" }},
		{"fork", "open, ready", func(_ *testing.T, m *epicPermitFixture) { m.remote["pr"].(map[string]any)["isCrossRepository"] = true }},
		{"rollback", "Rollback", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["pr"].(map[string]any)["body"] = "```markdown\n## Rollback\n```"
		}},
		{"changed rollback", "permission changed", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["pr"].(map[string]any)["body"] = "## Rollback\nRestore prior tree."
		}},
		{"new default branch", "default branch changed", func(_ *testing.T, m *epicPermitFixture) {
			m.remote[""].(map[string]any)["default_branch"] = m.request.Target.Branch
		}},
		{"default tip", "default branch tip changed", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["git/ref/heads/trunk"] = practiceBranchRef("trunk", m.request.Head)
		}},
		{"epic tip", "epic branch tip changed", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, m.request.Head)
		}},
		{"default rules absent", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["rules/branches/trunk?per_page=100"] = []any{[]any{}}
		}},
		{"epic rules absent", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["rules/branches/"+url.PathEscape(m.request.Target.Branch)+"?per_page=100"] = []any{[]any{}}
		}},
		{"default bypass", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["rulesets/1?includes_parents=true"].(map[string]any)["bypass_actors"] = []any{map[string]any{"actor_id": 1}}
		}},
		{"epic bypass unknown", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			delete(m.remote["rulesets/2?includes_parents=true"].(map[string]any), "bypass_actors")
		}},
		{"epic rules disabled", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["rulesets/2?includes_parents=true"].(map[string]any)["enforcement"] = "evaluate"
		}},
		{"epic without PR protection", "lacks active", func(_ *testing.T, m *epicPermitFixture) { m.removeEpicRule(0) }},
		{"epic without force-push protection", "lacks active", func(_ *testing.T, m *epicPermitFixture) { m.removeEpicRule(1) }},
		{"epic without deletion protection", "lacks active", func(_ *testing.T, m *epicPermitFixture) { m.removeEpicRule(2) }},
		{"epic strict off", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			m.epicStatusRule()["strict_required_status_checks_policy"] = false
		}},
		{"epic rules wrong app", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			m.epicStatusRule()["required_status_checks"].([]map[string]any)[0]["integration_id"] = 1
		}},
		{"epic rules missing shard", "lacks active", func(_ *testing.T, m *epicPermitFixture) {
			checks := m.epicStatusRule()["required_status_checks"].([]map[string]any)
			m.epicStatusRule()["required_status_checks"] = checks[1:]
		}},
		{"red default CI", "default branch CI is not green", func(_ *testing.T, m *epicPermitFixture) {
			r := m.remote["actions/runs?head_sha="+m.request.Base+"&per_page=100&page=1&branch=trunk&event=push"].(map[string]any)["runs"].([]github.WorkflowRun)
			r[0].Conclusion = "failure"
		}},
		{"skipped shard", "GitHub check tests (0): skipped", func(_ *testing.T, m *epicPermitFixture) { m.headChecks()[1]["conclusion"] = "skipped" }},
		{"failed check", "GitHub check checks: failure", func(_ *testing.T, m *epicPermitFixture) { m.headChecks()[0]["conclusion"] = "failure" }},
		{"failed check on a running task workflow", "GitHub check checks: failure", func(_ *testing.T, m *epicPermitFixture) {
			workflow := m.remote["actions/runs/23"].(map[string]any)
			workflow["status"], workflow["conclusion"] = "in_progress", ""
			m.headChecks()[0]["conclusion"] = "failure"
		}},
		{"pending check beside pass", "unfinished", func(_ *testing.T, m *epicPermitFixture) {
			checks := append(m.headChecks(), map[string]any{"id": 900, "name": "quality", "head_sha": m.request.Head, "status": "queued", "conclusion": nil, "completed_at": nil, "app": map[string]any{"id": 15368}})
			m.remote[m.checkPath()] = practiceCollection("check_runs", checks)
		}},
		{"missing shard", "missing successful GitHub Actions check tests (3)", func(_ *testing.T, m *epicPermitFixture) {
			checks := m.headChecks()
			m.remote[m.checkPath()] = practiceCollection("check_runs", append(checks[:4], checks[5:]...))
		}},
		{"wrong app", "missing successful GitHub Actions check checks", func(_ *testing.T, m *epicPermitFixture) { m.headChecks()[0]["app"] = map[string]any{"id": 1} }},
		{"wrong check head", "invalid check run identity", func(_ *testing.T, m *epicPermitFixture) { m.headChecks()[0]["head_sha"] = m.request.Base }},
		{"incomplete check pages", "pagination", func(_ *testing.T, m *epicPermitFixture) {
			m.remote[m.checkPath()].([]any)[0].(map[string]any)["total_count"] = 7
		}},
		{"failed commit status", "lacks a unique successful result", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["commits/"+m.request.Head+"/status?per_page=100"] = []any{map[string]any{"sha": m.request.Head, "total_count": 1, "statuses": []map[string]any{{"context": "external", "state": "failure"}}}}
		}},
		{"latest CI skipped", "no successful completion", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["actions/runs/23"].(map[string]any)["conclusion"] = "skipped"
		}},
		{"rerun failed", "PR CI workflow changed during observation", func(_ *testing.T, m *epicPermitFixture) {
			// The list still reports successful attempt 1, but the detail
			// reports a failed rerun before permission can be rechecked.
			detail := maps.Clone(m.remote["actions/runs/23"].(map[string]any))
			detail["run_attempt"], detail["conclusion"] = 2, "failure"
			m.remote["actions/runs/23"] = detail
		}},
		{"new CI queued", "no successful completion", func(_ *testing.T, m *epicPermitFixture) {
			runs := m.remote["actions/runs?head_sha="+m.request.Head+"&per_page=100&page=1&branch=task&event=pull_request"].(map[string]any)
			old := runs["runs"].([]any)[0].(map[string]any)
			next := map[string]any{}
			for k, v := range old {
				next[k] = v
			}
			next["id"], next["html_url"], next["status"], next["conclusion"] = 24, "https://github.com/example/practice/actions/runs/24", "queued", ""
			runs["total_count"], runs["runs"] = 2, []any{old, next}
		}},
		{"CI on another PR", "no matching pull request", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["actions/runs/23"].(map[string]any)["pull_requests"].([]any)[0].(map[string]any)["number"] = 64
		}},
		{"job from wrong attempt", "does not match", func(_ *testing.T, m *epicPermitFixture) {
			m.jobs()[0]["check_run_url"] = "https://api.github.com/repos/example/practice/check-runs/999"
		}},
		{"job missing", "lacks job", func(_ *testing.T, m *epicPermitFixture) {
			m.remote[practiceAttemptJobs] = practiceCollection("jobs", m.jobs()[1:])
		}},
		{"no tested tree", "no artifact", func(_ *testing.T, m *epicPermitFixture) {
			m.remote[practiceArtifacts] = practiceCollection("artifacts", []map[string]any{})
		}},
		{"artifact from earlier attempt", "outside the current quality job", func(_ *testing.T, m *epicPermitFixture) {
			m.remote[practiceArtifacts].([]any)[0].(map[string]any)["artifacts"].([]map[string]any)[0]["created_at"] = "2026-12-25T09:59:59Z"
		}},
		{"artifact body other tree", "artifact differs", func(t *testing.T, m *epicPermitFixture) {
			m.remote[practiceZip] = practiceTreeZip(t, strings.Repeat("b", 40), practiceTestedCommit, practiceRunURL)
		}},
		{"artifact body other run", "artifact differs", func(t *testing.T, m *epicPermitFixture) {
			m.remote[practiceZip] = practiceTreeZip(t, m.tree, practiceTestedCommit, "https://github.com/example/practice/actions/runs/24")
		}},
		{"tested commit other tree", "different parents or tree", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["git/commits/"+practiceTestedCommit].(map[string]any)["tree"] = strings.Repeat("b", 40)
		}},
		{"tested commit other base", "different parents or tree", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["git/commits/"+practiceTestedCommit].(map[string]any)["parents"] = []string{strings.Repeat("b", 40), m.request.Head}
		}},
		{"tested commit other head", "different parents or tree", func(_ *testing.T, m *epicPermitFixture) {
			m.remote["git/commits/"+practiceTestedCommit].(map[string]any)["parents"] = []string{m.request.Base, strings.Repeat("b", 40)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.remote = m.greenResponses(t)
			tc.change(t, m)
			m.refuseRecheck(t, permit, tc.want)
		})
	}
}

func (m *epicPermitFixture) epicStatusRule() map[string]any {
	return m.remote["rules/branches/"+url.PathEscape(m.request.Target.Branch)+"?per_page=100"].([]any)[0].([]map[string]any)[3]["parameters"].(map[string]any)
}

func (m *epicPermitFixture) checkPath() string {
	return "commits/" + m.request.Head + "/check-runs?filter=all&per_page=100"
}

func (m *epicPermitFixture) headChecks() []map[string]any {
	return m.remote[m.checkPath()].([]any)[0].(map[string]any)["check_runs"].([]map[string]any)
}

func (m *epicPermitFixture) jobs() []map[string]any {
	return m.remote[practiceAttemptJobs].([]any)[0].(map[string]any)["jobs"].([]map[string]any)
}

func (m *epicPermitFixture) removeEpicRule(i int) {
	pages := m.remote["rules/branches/"+url.PathEscape(m.request.Target.Branch)+"?per_page=100"].([]any)
	rules := pages[0].([]map[string]any)
	pages[0] = append(rules[:i], rules[i+1:]...)
}
