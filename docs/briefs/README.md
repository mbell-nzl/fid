# Briefs

Approved briefs live at `docs/briefs/<id>.md`. Name the brief after its epic
or task, using the RESET row ID when there is one, otherwise the fid ID. Set
the issue's `spec_md_path` to that repo-relative path. A task can link to its
epic's brief. The brief must reach `main` before the loop builds from it.

The orchestrator role writes briefs with Mark during planning, or on its own
for agent-filed tasks whose design is already settled. An unsettled design
goes back to Mark; the builder parks with its question instead of guessing.

A brief holds design reasoning the issue's criteria cannot carry. Many
tasks need no brief. [AGENTS.md](../../AGENTS.md) overrides the installed
`plan-work` brief template where it asks for criteria, lanes or validations.
Keep these, along with the work's scope, order, status, checks and evidence,
in the fid issue. A human check's steps and pass result belong in its recipe
in `docs/recipes/`.

## When to delete files

- A task's own brief goes when the task is done, even if its epic is still
  open or the task has no epic.
- An epic's brief goes when the epic closes or is cancelled.
- A human check's recipe goes when the epic that uses it closes or is
  cancelled, unless an open epic also uses the recipe.

Move any lasting content to a spec or ADR before deleting the files. The
orchestrator deletes them in its next docs pull request, never in the task's
own pull request.

Git keeps the old versions. To read a deleted brief as it was built, get the
merge commit from `fid show <task>` for the task whose work used the brief,
then run `git show <merge commit>:<path>` using the brief's repo-relative
path.
