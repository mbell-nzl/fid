-- Keep the decision IDs, question order and all foreign-key references.
CREATE TEMP TABLE saved_epic_plan_acceptances AS SELECT rowid AS saved_rowid, * FROM epic_plan_acceptances;
DROP TABLE epic_plan_acceptances;
CREATE TEMP TABLE saved_finding_closures AS SELECT rowid AS saved_rowid, * FROM finding_closures;
DROP TABLE finding_closures;
CREATE TEMP TABLE saved_questions AS SELECT rowid AS saved_rowid, * FROM questions;
DROP TABLE questions;
ALTER TABLE person_decisions RENAME TO previous_person_decisions;

CREATE TABLE "person_decisions" (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK (kind IN ('takeover', 'cancel', 'answer', 'close-finding', 'approve', 'waive', 'close-epic', 'accept', 'rework-allowance', 'approve-epic', 'pass-validation')),
 actor TEXT NOT NULL CHECK (actor GLOB 'human:?*' OR (kind='answer' AND actor GLOB 'agent:?*')),
 subject_type TEXT NOT NULL CHECK (subject_type IN ('task', 'epic', 'subtask')),
 subject_id TEXT NOT NULL REFERENCES issues(id),
 reason TEXT NOT NULL CHECK (length(trim(reason)) > 0),
 binding_id TEXT NOT NULL,
 decided_at TEXT NOT NULL,
 binding_json TEXT,
 CHECK (kind IN ('answer', 'close-finding', 'approve', 'waive', 'approve-epic', 'pass-validation') OR binding_id = subject_id),
 CHECK (kind NOT IN ('close-finding','approve', 'waive') OR subject_type = 'task'),
 CHECK (kind NOT IN ('close-epic','approve-epic','pass-validation') OR subject_type = 'epic'),
 CHECK (kind='answer' OR kind='close-epic' OR ((kind IN ('approve', 'waive','rework-allowance','approve-epic','pass-validation')) = (binding_json IS NOT NULL))),
 CHECK (kind != 'answer' OR ((actor GLOB 'agent:?*') = (binding_json IS NOT NULL))),
 CHECK (kind != 'rework-allowance' OR subject_type='task'),
 CHECK (kind != 'accept' OR subject_type IN ('task','subtask'))
);
INSERT INTO person_decisions(rowid,id,kind,actor,subject_type,subject_id,reason,binding_id,decided_at,binding_json)
  SELECT rowid,* FROM previous_person_decisions;
DROP TABLE previous_person_decisions;

CREATE TABLE epic_plan_acceptances (
 issue_id TEXT PRIMARY KEY REFERENCES issues(id),
 decision_id TEXT NOT NULL REFERENCES person_decisions(id)
);
INSERT INTO epic_plan_acceptances(rowid, issue_id, decision_id) SELECT * FROM saved_epic_plan_acceptances;
DROP TABLE saved_epic_plan_acceptances;

CREATE TABLE finding_closures (
 finding_id TEXT PRIMARY KEY REFERENCES round_findings(id),
 round_id TEXT REFERENCES review_rounds(id),
 decision_id TEXT UNIQUE REFERENCES person_decisions(id),
 disposition TEXT NOT NULL CHECK (disposition IN ('resolved', 'not-applicable', 'closed')),
 reason TEXT NOT NULL CHECK (length(trim(reason)) > 0),
 CHECK ((round_id IS NULL) != (decision_id IS NULL)),
 CHECK ((decision_id IS NOT NULL) = (disposition = 'closed'))
);
INSERT INTO finding_closures(rowid, finding_id, round_id, decision_id, disposition, reason) SELECT * FROM saved_finding_closures;
DROP TABLE saved_finding_closures;

CREATE TABLE questions (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 hold_id TEXT NOT NULL REFERENCES holds(id),
 text TEXT NOT NULL CHECK (length(trim(text)) > 0),
 asker TEXT NOT NULL,
 asked_at TEXT NOT NULL,
 resolved_at TEXT,
 resolution TEXT CHECK (resolution IN ('answered', 'cancelled', 'finished-before-answer')),
 decision_id TEXT UNIQUE REFERENCES person_decisions(id),
 CHECK ((resolved_at IS NULL) = (resolution IS NULL)),
 CHECK ((resolution IS 'answered') = (decision_id IS NOT NULL))
);
INSERT INTO questions(rowid, id, task_id, hold_id, text, asker, asked_at, resolved_at, resolution, decision_id) SELECT * FROM saved_questions;
DROP TABLE saved_questions;

CREATE UNIQUE INDEX questions_one_open_per_task ON questions(task_id) WHERE resolved_at IS NULL;
