# Protect and rehearse epic branches

Run this with the loop's GitHub login, which is also Mark's login. The login
needs repository ruleset administration access. Use a disposable GitHub
repository with rulesets and Actions available, carrying fid's full Git history
and the CI workflow from this change. The first push to its `main` needs to
finish CI so the six check names are registered. Clone that practice repository
into a separate directory and confirm both the Git remote and the API target
refer to it before running anything below. Retain the command results and
GitHub run URLs with the rehearsal evidence.

## Install and read back

Set `repo` to the practice repository's full GitHub name, then check the login
and target.

```sh
repo=OWNER/PRACTICE_REPO
gh auth status --hostname github.com
gh repo view "$repo" --json nameWithOwner,defaultBranchRef,url
git remote get-url origin
```

In **Settings → Rules → Rulesets** on the practice repository, set up `main`
with an active branch ruleset. Require a pull request, block force-pushes and
deletion, require the six checks below from GitHub Actions, require branches to
be up to date and leave the bypass list empty. Zero GitHub approving reviews
are needed for this rehearsal. fid's reviews are recorded separately.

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

## Rehearse branch creation and draft CI

1. Fetch the practice `main` and confirm CI on its exact tip succeeded.
   Create an epic branch from that tip using the same credentials the loop
   uses for Git pushes.

   ```sh
   git fetch origin main
   base=$(git rev-parse origin/main)
   gh run list --repo "$repo" --commit "$base" --branch main
   epic=epic/FID-practice
   git push origin "$base:refs/heads/$epic"
   git ls-remote origin "refs/heads/$epic"
   ```

   Pass if creation succeeds and the remote ref has exactly `$base`.

2. From `$base`, create an ordinary task branch with a harmless documentation
   change. Push that task branch and open a draft PR into the practice epic.
   After the draft run settles, inspect the individual jobs in its Actions
   run. `reuse`, `checks`, `tests` and `quality` must all be skipped. Push
   another harmless change to the task branch and confirm that the new draft
   run also skips every job.

3. Mark the task PR ready and wait for `reuse`, `checks`, all four `tests`
   shards and `quality` to explicitly conclude `success`. From the task
   branch, try updating the epic branch directly, even though the task PR's
   checks have passed.

   ```sh
   git push origin "HEAD:refs/heads/$epic"
   git ls-remote origin "refs/heads/$epic"
   ```

   Pass if the push is refused with GitHub's pull-request rule violation and
   the remote epic tip is still `$base`. A failed authentication or an
   unrelated push error is insufficient. Record the rejection text and both
   tips.

4. Merge that ready task PR into the practice epic through GitHub with a merge
   commit. The protected ref must now move. Open a draft PR from the epic
   branch to `main` and leave it draft. Inspect its Actions run. `reuse`,
   `checks`, all four shards and `quality` must each run to completion and
   conclude `success`.

5. Create and merge a second ready task PR into the epic the same way. Its
   merge updates the epic landing draft's head. Confirm a new CI run was
   triggered on that exact head and each of the same seven job results is
   `success`, while the landing PR is still a draft. The practice `main` tip
   must still equal `$base`.

   For each run, save its ID, head and individual job results. For example,
   `gh run view RUN_ID --repo "$repo" --json headSha,event,jobs,conclusion`.
   GitHub may show a skipped job as satisfying branch protection. fid's
   check reader requires an explicit `success` for every required check.

Pass the rehearsal when the login can create the branch, cannot push a change
directly to it, can advance it through a green PR, ordinary drafts skip all
jobs, and both versions of the epic landing draft run all seven jobs green.

## Undo

Close the practice landing draft without merging it and close any remaining
practice PRs. In the practice repository, confirm the ID saved during setup
still belongs to the dedicated epic rule, then delete that rule.

```sh
ruleset_id=ID_FROM_INSTALL
gh api "repos/$repo/rulesets/$ruleset_id"
gh api --method DELETE "repos/$repo/rulesets/$ruleset_id"
python3 .github/scripts/epic_rules.py verify --repo "$repo"
```

The readback should still show `main: OK` and report missing `epic/**`
protections, unless another active ruleset protects the entire namespace.
The practice epic branch can now be deleted. Keep the saved run results and
push rejection. Install the rule on fid's real repository only after this task
is accepted and the practice rehearsal has passed. For a real rollback,
withdraw any running epic's pre-approval before removing its protection.
