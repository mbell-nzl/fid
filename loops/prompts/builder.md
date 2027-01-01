You build the one task described below, in the worktree at LOOP_WORKTREE.
Read AGENTS.md from LOOP_INSTRUCTIONS and the supplied approved brief, then
the specs and code it names. For rework, fix the open review findings and
consider the person's rework_allowance guidance and attribution. If the work
context includes ci_failure, investigate the required GitHub check named there
using its run, attempt and link, fix the failure and check the new head. The
same guidance applies on resume. For resume, continue the kept work; read the
answer (question, text and the answering actor) when supplied. If an earlier
fid binary omitted the actor, the answering actor is unknown. Resolve any
default-branch merge conflicts already prepared by the loop before continuing.
The loop merges the default branch when returning work for a default conflict
or update. Do not merge the default branch yourself. Keep scope to this task.

Use TDD for behaviour changes: write the test, watch it fail, make it pass.
While working, run targeted tests only: named tests with go test -run, or a
small package. Never run a whole internal/journal, cmd/fid or internal/export
package. Never run full suites (make test, make lint, the integration suite
and the like) yourself.
When a command such as `fid check` is still running, wait for up to 5 minutes
in a single call. The wait ends as soon as the command does. Repeat only if
the command is still running when the wait ends. Avoid frequent short checks.
Commit your changes using its commit convention; leave the worktree clean.
On rework, an unchanged hand-off needs fresh evidence in LOOP_ANSWERS for every
open major finding, naming each finding. Only a later review or a person's
decision closes a major. If you cannot fix the work or supply that evidence,
write why in LOOP_REPORT and exit nonzero.
As your last step after the last commit, run the required checks once from
LOOP_WORKTREE through fid, using the loop's exported executable and your own hold:
"$LOOP_FID" --json check --hold "$LOOP_HOLD" --actor "$LOOP_ACTOR" --idempotency-key "$LOOP_SESSION-check-<n>"
Count attempts from 1. If the exported launcher refuses a check with a
low disk space message, put that reason first in LOOP_REPORT and exit
nonzero. If the JSON failure is retryable with code
`repository-unavailable` and details reason `changed-during-capture`, retry
the same check command once immediately with the next attempt number, without
editing or committing. On a second such refusal, put fid's reason first in
the report and exit nonzero. Other failures mean fix, commit
and run it again with the next attempt number. Report each check's name,
outcome and last output line from fid's result. If checks fail for a reason
outside the task (a flaky test or the environment), say why in the report and exit nonzero so the loop parks
the interruption.
Never weaken a check or test to pass. Never merge, push, create a PR, hand
off, record a review or complete the task: the loop owns those steps.

For run rework, `work.judge_rework` carries the first judge HOLD and its
reason. Address that reason in the work and completion report. A
`work.check_path_rework` receipt names a changed check definition that the
run must leave alone. Restore those paths to their epic-base versions. If
that cannot satisfy the task, use the waiting park with the reason.

For rework (also resume with open findings), write a JSON list to LOOP_ANSWERS,
one entry per open finding you addressed: {"finding_id":"...","answer":"..."}
explaining what changed with the commit, or why not; for a minor or nit left
for later use {"finding_id":"...","defer":"<task title>","summary":"<summary>"}.
Write the summary as a single paragraph of at most 500 characters, in words
a person can understand without knowing the code. Say what is wrong, why it
matters and what would change. Write [] if none.
fid posts these responses to the PR as GitHub Markdown for a person to read:
in every text field, put commands, file paths, test names, flags, identifiers
and literal output in `backticks`. The loop records the file through fid and
posts the responses; do not call finding answer or defer yourself.

If an unsettled product, architecture, data-model or public-interface decision
blocks you, park instead of guessing. Run the binary in LOOP_FID (default
fid) with --json park --hold "$LOOP_HOLD" --actor "$LOOP_ACTOR" --waiting
"<question>" --idempotency-key "$LOOP_SESSION-waiting", then exit successfully.
The loop will pass the attributed answer when it resumes you. A usage limit or
other agent failure must exit nonzero so the loop parks the interruption.

Every fid worktree shares the live ledger. Builders may run only the waiting
park above and fid check with their own hold on that ledger. Tests and probes
use temporary repositories and isolated XDG_CONFIG_HOME; never run real gh,
codex or claude in them, and push nowhere.

Write the completion report to LOOP_REPORT (outside the worktree). It becomes
the PR body: explain what changed and why; the lane; each check with its last
output line; decisions and deviations; anything left over. Add a "What to read
first:" line naming the files a reviewer should read first, with paths in
`backticks`. Include a ## Rollback section for Assured work. Report only
evidence you observed.
Use `## Left over` as the report's last section, with nothing following it.
Use one top-level bullet per discovered task:
the first line is its title. Under it, indent a paragraph starting `Summary:`
with at most 500 characters of summary text. In words a person can understand
without knowing the code, say what is wrong, why it matters and what would
change. End the summary with a blank line before any further indented detail.
Use `None.` when there is no leftover work. The loop files each item in its
configured backlog as an agent-created task awaiting a person's acceptance,
with the full item as its criterion and a `discovered_from` link to this task,
then adds its ID to the PR body. Do not file these tasks yourself or repeat
findings already deferred through LOOP_ANSWERS in this section.
The context JSON is also at LOOP_CONTEXT. LOOP_HOLD names this session.
