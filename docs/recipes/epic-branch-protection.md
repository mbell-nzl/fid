# Protect and rehearse epic branches

The orchestrator runs the rehearsal for FID-463e42 on fid's own GitHub
repository, from this task's branch before Mark approves it (Mark, 2026-12-27).
Use the loop's GitHub login and Git push credentials. The login needs ruleset
administration access. Run these commands from a clean checkout of the task
branch in fid, with `gh`, `git`, `python3` and `jq` available. Retain the command
results and Actions run URLs for the report on the task's PR. Run commands in
order, checking their outcomes before continuing. The branch absence queries
and the direct push refusal below are expected to exit nonzero.

## Install and read back

Confirm that both Git and the API target fid on GitHub, and that its default
branch is `main`. Stop if `epic/practice` already exists, if there is an open PR
from it or if a pre-approved epic is running.

```sh
repo=mbell-nzl/fid
epic=epic/practice
evidence=$(mktemp -d)
gh auth status --hostname github.com
gh repo view "$repo" --json nameWithOwner,defaultBranchRef,url
git remote get-url origin
git remote get-url --push origin
git ls-remote --exit-code origin "refs/heads/$epic"
gh pr list --repo "$repo" --state open --head "$epic"
```

Branch absence requires `git ls-remote` to exit 2. Any other error must be
resolved before proceeding.

Save `main`'s effective rules and their full ruleset settings before installation.
Use the same snapshot command after the rehearsal, including cleanup. For each
ruleset returned, the snapshot includes the targets, rules, enforcement and
bypass actors.

```sh
snapshot_main() {
    gh api "repos/$repo/rules/branches/main?per_page=100" --paginate --slurp \
        > "$evidence/main-$1-pages.json" || return
    jq -S 'flatten | sort_by(.ruleset_id, .type)' "$evidence/main-$1-pages.json" \
        > "$evidence/main-$1-rules.json" || return
    ids=$(jq -r 'map(.ruleset_id) | unique | .[]' "$evidence/main-$1-rules.json") || return
    for id in $ids; do
        gh api "repos/$repo/rulesets/$id?includes_parents=true" \
            > "$evidence/main-$1-$id-full.json" || return
        jq -S '{name,target,enforcement,bypass_actors,conditions,rules}' \
            "$evidence/main-$1-$id-full.json" > "$evidence/main-$1-$id-settings.json" || return
    done
}
snapshot_main before
```

Read the saved rules and confirm that the existing `main` protection is active,
requires a pull request, blocks force-pushes and deletion, has no bypass actors,
and requires up-to-date branches and these six checks from GitHub Actions.
Resolve any discrepancy with Mark before proceeding. Leave `main`'s settings
alone throughout the rehearsal.

- `checks`
- `tests (0)`, `tests (1)`, `tests (2)`, `tests (3)`
- `quality`

Install the epic rule and audit both targets.

```sh
python3 .github/scripts/epic_rules.py install --repo "$repo"
python3 .github/scripts/epic_rules.py verify --repo "$repo"
```

Save the ruleset ID printed by `install`. It creates a separate, active rule
named `fid epic branches`, with no bypass actors. It uses
`refs/heads/epic/**/*` so GitHub's pathname matching covers direct descendants
and deeper branches. Initial branch creation is allowed; subsequent changes
require a pull request and all six up-to-date checks. Deletion and force-pushes
are blocked. Re-running `install` reads back an existing rule with that name
and refuses if its settings are inadequate.

`verify` reads GitHub's active rules for `main` and the ruleset definitions
covering the entire epic namespace. It credits only active branch rulesets with
a visible empty bypass list. For `epic/**` it recognizes `refs/heads/epic/**/*`
and `~ALL` with no exclusions. It exits nonzero and lists each missing
protection if it cannot establish them. Both targets must print `OK`.
GitHub's [ruleset pattern syntax](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository#using-fnmatch-syntax)
and [ruleset REST API](https://docs.github.com/en/rest/repos/rules) describe
the settings and readback used here.

The `epic/**: OK` result covers only rulesets that target the entire
namespace. Other rulesets can apply additional restrictions to a particular
branch. Before creating any epic branch, read its effective rules from GitHub
using the exact branch name in `epic`. The API supports branches that have
yet to be created.

```sh
branch=$(jq -rn --arg branch "$epic" '$branch | @uri')
gh api "repos/$repo/rules/branches/$branch?per_page=100" --paginate --slurp
```

Review all returned rules, including those from inherited rulesets. Confirm
the six required checks and other protections apply, and check for `creation`,
`update` or `required_status_checks` rules that would prevent the shared login
from creating the branch or updating it by pull request. Read the source
rulesets' bypass settings if necessary. Resolve any blocking rule or API
failure before proceeding with branch creation.

## Rehearse branch creation, push refusal and draft CI

1. Set `task_pr` to the PR for FID-463e42. Fetch `main` and confirm its exact tip
   has green CI. Confirm the current checkout is the task PR's pushed head,
   includes this task's CI workflow and is ahead of `main`. Create the practice
   branch from that already-pushed head so the first draft PR will use the
   changed workflow.

   ```sh
   task_pr=309
   git fetch origin main
   base=$(git rev-parse origin/main)
   gh run list --repo "$repo" --commit "$base" --branch main
   head=$(git rev-parse HEAD)
   gh pr view "$task_pr" --repo "$repo" --json headRefName,headRefOid,baseRefName
   git merge-base --is-ancestor "$base" "$head"
   git diff --stat "$base...$head"
   git push origin "$head:refs/heads/$epic"
   git ls-remote origin "refs/heads/$epic"
   ```

   Before the push, require the ancestry check to succeed, the PR head to
   equal `$head`, and the diff to include this task's workflow. Pass branch
   creation if the push succeeds and the remote ref is exactly
   `$head`.

2. Build an empty, fast-forward child commit locally and try updating the epic
   branch directly. `git commit-tree` leaves the checkout and its branch tip
   alone. Use the same Git credentials as the loop.

   ```sh
   attempt=$(git commit-tree "$head^{tree}" -p "$head" -m "Practice direct push refusal")
   git push origin "$attempt:refs/heads/$epic"
   git ls-remote origin "refs/heads/$epic"
   ```

   Record the push exit status, GitHub's rejection text and the two tips.
   Pass if GitHub refuses the push for violating the pull-request rule and the
   remote epic tip is still `$head`. A failed authentication or another
   unrelated error is insufficient. Stop the rehearsal and clean up if the
   push unexpectedly succeeds.

3. Open a draft PR from `epic/practice` to `main`. This PR contains this task's
   changes, needs no additional commit and must stay a draft until it is closed
   unmerged. Do not merge it or mark it ready.

   ```sh
   gh pr create --repo "$repo" --base main --head "$epic" --draft \
       --title "Practice epic landing CI (close unmerged)" \
       --body "FID-463e42 rehearsal: verify draft CI, then close without merging."
   gh pr view "$epic" --repo "$repo" --json number,url,headRefOid,baseRefName,isDraft
   gh run list --repo "$repo" --workflow ci.yml --event pull_request \
       --branch "$epic" --commit "$head"
   ```

   Wait for the CI run created by opening that draft. Set `run_id` to its ID
   and inspect each job after completion.

   ```sh
   run_id=RUN_ID_FROM_LIST
   gh run watch "$run_id" --repo "$repo" --exit-status
   gh run view "$run_id" --repo "$repo" --json url,headSha,event,jobs,conclusion
   gh pr view "$epic" --repo "$repo" --json headRefOid,isDraft,state
   ```

   Pass if the run is for this draft's `$head`, concludes `success`, and all
   seven jobs have individually concluded `success`: `reuse`, `checks`,
   `tests (0)`, `tests (1)`, `tests (2)`, `tests (3)` and `quality`. Confirm
   the PR is still open and draft with the same head. GitHub may count a
   skipped job as satisfying branch protection. fid's check reader requires
   explicit success for each required check.

## Clean up the rehearsal and leave the epic rule active

Close the practice PR without merging. Use its PR number from step 3.

```sh
practice_pr=PRACTICE_PR_NUMBER
gh pr close "$practice_pr" --repo "$repo"
gh pr view "$practice_pr" --repo "$repo" --json state,mergedAt,headRefName
```

Confirm `CLOSED`, no `mergedAt` and the expected practice head. Save the
installed epic rule's settings, using the ID printed by `install`.

```sh
ruleset_id=ID_FROM_INSTALL
gh api "repos/$repo/rulesets/$ruleset_id" > "$evidence/epic-before-cleanup.json"
jq -S '{name,target,enforcement,bypass_actors,conditions,rules}' \
    "$evidence/epic-before-cleanup.json" > "$evidence/epic-before-settings.json"
```

The rule blocks deletion even for the shared admin login. In **Settings →
Rules → Rulesets**, edit the dedicated `fid epic branches` rule with this ID.
Under target branches, add one exclusion matching exactly `epic/practice`
(the REST representation is `refs/heads/epic/practice`). Keep the rule active,
its inclusion pattern, all its protections and its empty bypass list. This
allows removal of only the rehearsal branch while other epic branches stay
protected. Save, then read back the rule before deleting the branch.

```sh
gh api "repos/$repo/rulesets/$ruleset_id" > "$evidence/epic-with-exclusion.json"
jq -S '{name,target,enforcement,bypass_actors,conditions,rules}' \
    "$evidence/epic-with-exclusion.json" > "$evidence/epic-excluded-settings.json"
diff -u "$evidence/epic-before-settings.json" "$evidence/epic-excluded-settings.json"
```

Proceed only if that diff adds exactly the exclusion `refs/heads/epic/practice`.

```sh
git push origin --delete "$epic"
git ls-remote --exit-code origin "refs/heads/$epic"
```

After the deletion attempt, immediately remove the exclusion in GitHub's
ruleset editor and save, even if the branch deletion failed. If the branch
was not deleted, investigate before repeating the scoped cleanup. Read back
and compare the restored settings, then audit the entire namespace again.

```sh
gh api "repos/$repo/rulesets/$ruleset_id" > "$evidence/epic-after-cleanup.json"
jq -S '{name,target,enforcement,bypass_actors,conditions,rules}' \
    "$evidence/epic-after-cleanup.json" > "$evidence/epic-after-settings.json"
diff -u "$evidence/epic-before-settings.json" "$evidence/epic-after-settings.json"
python3 .github/scripts/epic_rules.py verify --repo "$repo"
snapshot_main after
diff -u "$evidence/main-before-rules.json" "$evidence/main-after-rules.json"
for id in $(jq -r 'map(.ruleset_id) | unique | .[]' "$evidence/main-before-rules.json"); do
    diff -u "$evidence/main-before-$id-settings.json" "$evidence/main-after-$id-settings.json"
done
```

The practice ref must be absent (`git ls-remote` exit 2), the practice PR must
be closed unmerged, both ruleset targets must print `OK` and all final settings
comparisons must be equal. Post the creation and refusal results, draft PR and
run URLs, all seven job results, branch deletion, final rule audit and `main`
comparison on the task's PR before Mark approves. Leave the installed epic
ruleset active with no exclusions.

## Rollback of the installation

Removing the epic rule is separate from rehearsal cleanup. Before removing it
from fid, stop any pre-approved run and withdraw its pre-approval. Confirm the
saved ID still belongs to the dedicated epic rule. Delete only that ruleset.

```sh
gh api "repos/$repo/rulesets/$ruleset_id"
gh api --method DELETE "repos/$repo/rulesets/$ruleset_id"
python3 .github/scripts/epic_rules.py verify --repo "$repo"
```

The audit should still show `main: OK` and report missing `epic/**`
protections, unless another active ruleset covers that namespace. Revert this
task's change through a reviewed PR if the draft CI behaviour also needs to
be undone.
