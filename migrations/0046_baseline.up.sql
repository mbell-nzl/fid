-- Baseline 46: the complete schema and fixed seeds produced by migrations 1–45.
-- Subsequent schema changes add migrations above this baseline.

CREATE TABLE acceptance_criteria (
  id       TEXT PRIMARY KEY,
  issue_id TEXT NOT NULL REFERENCES issues(id),
  ordinal  INTEGER NOT NULL,
  text     TEXT NOT NULL
);

CREATE TABLE activity_log (
  id               TEXT PRIMARY KEY,
  journal_event_id TEXT NOT NULL,
  ref_type         TEXT NOT NULL,
  ref_id           TEXT NOT NULL,
  event            TEXT NOT NULL,
  details          TEXT,
  actor            TEXT,
  occurred_at      DATETIME
);

CREATE TABLE agent_runs (
  id                   TEXT PRIMARY KEY,
  issue_id             TEXT REFERENCES issues(id),
  role                 TEXT NOT NULL,
  model                TEXT NOT NULL,
  tokens_in            INTEGER,
  tokens_out           INTEGER,
  price_in_per_mtok    REAL,
  price_out_per_mtok   REAL,
  cost_usd             REAL,
  token_breakdown_json TEXT,
  tool_call_count      INTEGER,
  provider_run_id      TEXT,
  provider_cost_usd    REAL,
  started_at           DATETIME,
  ended_at             DATETIME
);

CREATE TABLE check_files (
    check_id TEXT NOT NULL REFERENCES check_starts(id),
    path TEXT NOT NULL,
    artifact_id TEXT REFERENCES referenced_artifacts(id),
    reason TEXT,
    PRIMARY KEY(check_id, path),
    CHECK ((artifact_id IS NOT NULL AND reason IS NULL) OR (artifact_id IS NULL AND reason IS NOT NULL))
);

CREATE TABLE check_processes (
    check_id TEXT PRIMARY KEY REFERENCES check_starts(id),
    process_json TEXT NOT NULL
);

CREATE TABLE check_requests (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES issues(id),
    hold_id TEXT NOT NULL REFERENCES holds(id),
    actor TEXT NOT NULL,
    names_json TEXT NOT NULL,
    response_json TEXT
);

CREATE TABLE check_results (
    check_id TEXT PRIMARY KEY REFERENCES check_starts(id),
    result_json TEXT NOT NULL
);

CREATE TABLE check_starts (
    id TEXT PRIMARY KEY,
    request_id TEXT NOT NULL REFERENCES check_requests(id),
    task_id TEXT NOT NULL REFERENCES issues(id),
    name TEXT NOT NULL,
    start_json TEXT NOT NULL,
    UNIQUE(request_id, name)
);

CREATE TABLE ci_results (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 merge_id TEXT NOT NULL REFERENCES merge_observations(id),
 repository TEXT NOT NULL,
 run_id INTEGER NOT NULL CHECK (run_id > 0),
 attempt INTEGER NOT NULL CHECK (attempt > 0),
 record_json TEXT NOT NULL,
 UNIQUE (repository, run_id, attempt, merge_id)
);

CREATE TABLE completions (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL UNIQUE REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 merge_id TEXT NOT NULL REFERENCES merge_observations(id),
 record_json TEXT NOT NULL
);

CREATE TABLE default_conflicts (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES issues(id),
    hold_id TEXT NOT NULL REFERENCES holds(id),
    record_json TEXT NOT NULL
);

CREATE TABLE epic_metadata (
  issue_id      TEXT PRIMARY KEY REFERENCES issues(id),
  scheduling    TEXT NOT NULL,
  brief_md_path TEXT,
  target_start  DATE,
  target_end    DATE
);

CREATE TABLE epic_plan_acceptances (
 issue_id TEXT PRIMARY KEY REFERENCES issues(id),
 decision_id TEXT NOT NULL REFERENCES person_decisions(id)
);

CREATE TABLE epic_validation_changes (
 epic_id TEXT NOT NULL REFERENCES issues(id),
 generation INTEGER NOT NULL CHECK(generation>0),
 ordinal INTEGER NOT NULL CHECK(ordinal>0),
 claim TEXT NOT NULL,
 verifier TEXT NOT NULL,
 recipe TEXT NOT NULL,
 removed INTEGER NOT NULL CHECK(removed IN (0,1)),
 PRIMARY KEY(epic_id,generation)
);

CREATE TABLE epic_validation_results (
 id TEXT PRIMARY KEY,
 epic_id TEXT NOT NULL REFERENCES issues(id),
 ordinal INTEGER NOT NULL,
 generation INTEGER NOT NULL,
 record_json TEXT NOT NULL
);

CREATE TABLE finding_closures (
 finding_id TEXT PRIMARY KEY REFERENCES round_findings(id),
 round_id TEXT REFERENCES review_rounds(id),
 decision_id TEXT UNIQUE REFERENCES person_decisions(id),
 disposition TEXT NOT NULL CHECK (disposition IN ('resolved', 'not-applicable', 'closed')),
 reason TEXT NOT NULL CHECK (length(trim(reason)) > 0),
 CHECK ((round_id IS NULL) != (decision_id IS NULL)),
 CHECK ((decision_id IS NOT NULL) = (disposition = 'closed'))
);

CREATE TABLE finding_responses (
 id TEXT PRIMARY KEY,
 finding_id TEXT NOT NULL REFERENCES round_findings(id),
 deferred_task_id TEXT UNIQUE REFERENCES issues(id),
 record_json TEXT NOT NULL
);

CREATE TABLE handoffs (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 hold_id TEXT NOT NULL UNIQUE REFERENCES holds(id),
 policy_snapshot INTEGER NOT NULL REFERENCES policy_snapshots(sequence),
 record_json TEXT NOT NULL
);

CREATE TABLE "holds" (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES issues(id),
  worktree_id TEXT NOT NULL,
  worktree_root TEXT NOT NULL,
  actor TEXT NOT NULL,
  since TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  replaces_hold_id TEXT UNIQUE REFERENCES "holds"(id),
  ended_at TEXT,
  end_reason TEXT CHECK (end_reason IN ('replaced', 'task-completed', 'task-cancelled', 'interrupted', 'takeover', 'waiting', 'review')),
  last_heartbeat_at TEXT,
  kept INTEGER NOT NULL DEFAULT 0 CHECK (kept IN (0, 1)),
  park_reason TEXT, model TEXT NOT NULL DEFAULT '', rework_at TEXT
 CHECK (rework_at IS NULL OR (end_reason IS 'review' AND rework_at >= ended_at)),
  CHECK ((ended_at IS NULL) = (end_reason IS NULL)),
  CHECK (expires_at > since),
  CHECK (last_heartbeat_at IS NULL OR (last_heartbeat_at >= since AND last_heartbeat_at < expires_at)),
  CHECK (kept = 0 OR (ended_at IS NOT NULL AND end_reason IN ('interrupted', 'waiting', 'review'))),
  CHECK ((park_reason IS NOT NULL) = (end_reason IS 'interrupted'))
);

CREATE TABLE idempotency_results (
  operation_scope TEXT NOT NULL,
  idempotency_key TEXT NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 128),
  request_digest TEXT NOT NULL,
  result_entity_id TEXT NOT NULL,
  result_event_id TEXT NOT NULL,
  aggregate_sequence INTEGER NOT NULL CHECK (aggregate_sequence > 0),
  result_json TEXT NOT NULL CHECK (json_valid(result_json)),
  created_at DATETIME NOT NULL, request_field_digests_json TEXT NOT NULL CHECK (json_valid(request_field_digests_json)),
  PRIMARY KEY (operation_scope, idempotency_key)
);

CREATE TABLE issue_creators (issue_id TEXT PRIMARY KEY REFERENCES issues(id) ON UPDATE CASCADE ON DELETE CASCADE, actor TEXT NOT NULL);

CREATE TABLE issue_labels (
  issue_id TEXT NOT NULL REFERENCES issues(id),
  label    TEXT NOT NULL REFERENCES labels(name),
  PRIMARY KEY (issue_id, label)
);

CREATE TABLE "issues" (
  id           TEXT PRIMARY KEY,
  kind         TEXT NOT NULL,
  parent_id    TEXT REFERENCES issues(id),
  title        TEXT NOT NULL,
  workflow_id  TEXT NOT NULL REFERENCES workflows(id),
  status       TEXT NOT NULL,
  priority     INTEGER,
  sequence     INTEGER,
  spec_md_path TEXT,
  owner_role   TEXT,
  owner_actor  TEXT,
  created_at   DATETIME,
  updated_at   DATETIME, revision INTEGER NOT NULL DEFAULT 1, lane TEXT CHECK (lane IS NULL OR (lane IN ('routine', 'standard', 'assured') AND kind = 'task')),
  CHECK (kind IN ('epic', 'task', 'subtask')),
  CHECK (priority IS NULL OR (priority >= 0 AND priority <= 5)),
  CHECK (sequence IS NULL OR sequence > 0),
  UNIQUE (parent_id, sequence),
  FOREIGN KEY (workflow_id, status)
    REFERENCES workflow_states(workflow_id, state)
);

CREATE TABLE labels (
  name        TEXT PRIMARY KEY,
  colour      TEXT,
  description TEXT
);

CREATE TABLE links (
  from_type  TEXT NOT NULL,
  from_id    TEXT NOT NULL,
  relation   TEXT NOT NULL,
  to_type    TEXT NOT NULL,
  to_id      TEXT NOT NULL,
  created_at DATETIME,
  PRIMARY KEY (from_type, from_id, relation, to_type, to_id)
);

CREATE TABLE merge_calls (
 handoff_id TEXT PRIMARY KEY REFERENCES handoffs(id),
 verdict TEXT NOT NULL CHECK(verdict IN ('MERGE','HOLD')),
 actor TEXT NOT NULL,
 reason TEXT NOT NULL,
 source_id TEXT NOT NULL,
 at TEXT NOT NULL
);

CREATE TABLE merge_holds (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 actor TEXT NOT NULL CHECK(actor GLOB 'human:?*'),
 reason TEXT NOT NULL CHECK(length(trim(reason))>0),
 at TEXT NOT NULL
);

CREATE TABLE merge_observations (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 merge_commit TEXT NOT NULL,
 record_json TEXT NOT NULL,
 UNIQUE (handoff_id, merge_commit)
);

CREATE TABLE "person_decisions" (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK (kind IN ('takeover', 'cancel', 'answer', 'close-finding', 'approve', 'waive', 'close-epic', 'accept', 'rework-allowance', 'approve-epic', 'pass-validation')),
 actor TEXT NOT NULL CHECK (actor GLOB 'human:?*'),
 subject_type TEXT NOT NULL CHECK (subject_type IN ('task', 'epic', 'subtask')),
 subject_id TEXT NOT NULL REFERENCES issues(id),
 reason TEXT NOT NULL CHECK (length(trim(reason)) > 0),
 binding_id TEXT NOT NULL,
 decided_at TEXT NOT NULL,
 binding_json TEXT,
 CHECK (kind IN ('answer', 'close-finding', 'approve', 'waive', 'approve-epic', 'pass-validation') OR binding_id = subject_id),
 CHECK (kind NOT IN ('close-finding','approve', 'waive') OR subject_type = 'task'),
 CHECK (kind NOT IN ('close-epic','approve-epic','pass-validation') OR subject_type = 'epic'),
 CHECK (kind='close-epic' OR ((kind IN ('approve', 'waive','rework-allowance','approve-epic','pass-validation')) = (binding_json IS NOT NULL))),
 CHECK (kind != 'rework-allowance' OR subject_type='task'),
 CHECK (kind != 'accept' OR subject_type IN ('task','subtask'))
);

CREATE TABLE policy_snapshots (
  sequence INTEGER PRIMARY KEY CHECK (sequence > 0),
  source_ref TEXT NOT NULL,
  source_commit TEXT,
  digest TEXT NOT NULL,
  effective_json TEXT NOT NULL CHECK (json_valid(effective_json)),
  CHECK ((source_ref = 'built-in defaults' AND source_commit IS NULL)
    OR (source_ref LIKE 'origin/%' AND source_commit IS NOT NULL))
);

CREATE TABLE projection_meta (
  key                       TEXT PRIMARY KEY CHECK (key = 'default'),
  journal_file              TEXT,
  journal_offset            INTEGER NOT NULL DEFAULT 0,
  last_event_id             TEXT,
  last_event_hash           TEXT,
  event_schema              INTEGER NOT NULL,
  projection_schema_version INTEGER NOT NULL,
  replay_status             TEXT NOT NULL,
  updated_at                DATETIME NOT NULL,
  CHECK (journal_offset >= 0),
  CHECK (replay_status IN ('clean', 'catching_up', 'rebuilding', 'error'))
);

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

CREATE TABLE referenced_artifacts (
  id TEXT PRIMARY KEY,
  digest TEXT NOT NULL UNIQUE,
  media_type TEXT NOT NULL,
  size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
  retention_class TEXT NOT NULL CHECK (retention_class = 'evidence'),
  availability TEXT NOT NULL CHECK (availability IN ('available','missing')),
  location_policy TEXT NOT NULL CHECK (location_policy = 'content-addressed'),
  created_at DATETIME NOT NULL,
  expires_at DATETIME
);

CREATE TABLE "review_claims" (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 stream TEXT NOT NULL CHECK(stream IN ('primary','separate','judge')),
 worktree_id TEXT NOT NULL,
 worktree_root TEXT NOT NULL,
 actor TEXT NOT NULL,
 model TEXT NOT NULL,
 since TEXT NOT NULL,
 last_heartbeat_at TEXT NOT NULL,
 expires_at TEXT NOT NULL,
 ended_at TEXT,
 binding_json TEXT NOT NULL,
 CHECK(expires_at>since)
);

CREATE TABLE "review_posts" (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 pr TEXT NOT NULL,
 url TEXT NOT NULL UNIQUE,
 render_version INTEGER NOT NULL CHECK(render_version IN (1,2)),
 digest TEXT NOT NULL,
 posted_at TEXT NOT NULL
);

CREATE TABLE review_rounds (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 record_json TEXT NOT NULL
);

CREATE TABLE round_findings (
 id TEXT PRIMARY KEY,
 round_id TEXT NOT NULL REFERENCES review_rounds(id),
 record_json TEXT NOT NULL
);

CREATE TABLE triage_events (
  id            TEXT PRIMARY KEY,
  epic_id       TEXT NOT NULL REFERENCES issues(id),
  issue_id      TEXT NOT NULL REFERENCES issues(id),
  triager_role  TEXT NOT NULL,
  source        TEXT NOT NULL,
  source_ref_id TEXT,
  verdict       TEXT NOT NULL,
  reasoning_md  TEXT,
  created_at    DATETIME
);

CREATE TABLE "usage_sessions" (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 hold_id TEXT NOT NULL,
 actor TEXT NOT NULL,
 model TEXT NOT NULL,
 role TEXT NOT NULL CHECK(role IN ('build','fix','review','judge')),
 stream TEXT NOT NULL CHECK((role='review' AND stream IN ('primary','separate')) OR (role='judge' AND stream='judge') OR (role IN ('build','fix') AND stream='')),
 format TEXT NOT NULL CHECK(format IN ('codex','claude')),
 input_digest TEXT NOT NULL,
 parser_revision TEXT NOT NULL,
 tool_version TEXT NOT NULL,
 version_source TEXT NOT NULL,
 uncached_input INTEGER NOT NULL CHECK(uncached_input>=0),
 cache_read INTEGER NOT NULL CHECK(cache_read>=0),
 cache_write INTEGER NOT NULL CHECK(cache_write>=0),
 output INTEGER NOT NULL CHECK(output>=0),
 reasoning INTEGER NOT NULL CHECK(reasoning>=0 AND reasoning<=output),
 total INTEGER NOT NULL CHECK(total>=0),
 record_json TEXT NOT NULL,
 recorded_at TEXT NOT NULL,
 UNIQUE(hold_id,input_digest)
);

CREATE TABLE workflow_states (
  workflow_id  TEXT NOT NULL REFERENCES workflows(id),
  state        TEXT NOT NULL,
  category     TEXT NOT NULL,
  ordinal      INTEGER,
  PRIMARY KEY (workflow_id, state)
);

CREATE TABLE workflow_transition_requires (
  workflow_id  TEXT NOT NULL,
  from_state   TEXT NOT NULL,
  to_state     TEXT NOT NULL,
  rule         TEXT NOT NULL,
  params_json  TEXT,
  FOREIGN KEY (workflow_id, from_state, to_state)
    REFERENCES workflow_transitions(workflow_id, from_state, to_state)
);

CREATE TABLE workflow_transitions (
  workflow_id  TEXT NOT NULL REFERENCES workflows(id),
  from_state   TEXT NOT NULL,
  to_state     TEXT NOT NULL,
  PRIMARY KEY (workflow_id, from_state, to_state)
);

CREATE TABLE workflows (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  applies_to  TEXT,
  active      BOOLEAN DEFAULT 1,
  created_at  DATETIME
);

CREATE INDEX check_starts_task ON check_starts(task_id);

CREATE INDEX ci_results_by_merge ON ci_results(merge_id);

CREATE UNIQUE INDEX finding_one_deferral ON finding_responses(finding_id) WHERE deferred_task_id IS NOT NULL;

CREATE INDEX handoffs_by_task ON handoffs(task_id);

CREATE UNIQUE INDEX holds_one_open_per_task ON holds(task_id) WHERE ended_at IS NULL OR kept = 1;

CREATE UNIQUE INDEX holds_one_open_per_worktree ON holds(worktree_id) WHERE ended_at IS NULL OR kept = 1;

CREATE INDEX idx_triage_issue_created ON triage_events(issue_id, created_at);

CREATE INDEX merge_observations_by_task ON merge_observations(task_id);

CREATE UNIQUE INDEX one_open_review_per_task ON review_claims(task_id) WHERE ended_at IS NULL;

CREATE UNIQUE INDEX one_open_review_per_worktree ON review_claims(worktree_id) WHERE ended_at IS NULL;

CREATE UNIQUE INDEX questions_one_open_per_task ON questions(task_id) WHERE resolved_at IS NULL;

CREATE INDEX review_rounds_by_task ON review_rounds(task_id);

CREATE INDEX usage_sessions_task ON usage_sessions(task_id);

CREATE TRIGGER acceptance_criteria_issue_kind_guard_insert
BEFORE INSERT ON acceptance_criteria
FOR EACH ROW
WHEN NOT EXISTS (
  SELECT 1
  FROM issues
  WHERE id = NEW.issue_id AND kind IN ('task', 'subtask')
)
BEGIN
  SELECT RAISE(ABORT, 'acceptance_criteria: issue_id must reference a task or subtask');
END;

CREATE TRIGGER activity_log_ref_integrity_guard_insert
BEFORE INSERT ON activity_log
FOR EACH ROW
WHEN NEW.ref_type != 'issue' OR NOT EXISTS (
  SELECT 1 FROM issues WHERE id = NEW.ref_id
)
BEGIN
  SELECT RAISE(ABORT, 'activity_log: ref_type/ref_id must resolve to an existing row');
END;

CREATE TRIGGER epic_metadata_issue_kind_guard_insert
BEFORE INSERT ON epic_metadata
FOR EACH ROW
WHEN NOT EXISTS (
  SELECT 1
  FROM issues
  WHERE id = NEW.issue_id AND kind = 'epic'
)
BEGIN
  SELECT RAISE(ABORT, 'epic_metadata: issue_id must reference an epic');
END;

CREATE TRIGGER holds_initial_heartbeat AFTER INSERT ON holds
WHEN NEW.last_heartbeat_at IS NULL
BEGIN UPDATE holds SET last_heartbeat_at = NEW.since WHERE id = NEW.id; END;

CREATE TRIGGER issues_kind_immutable
BEFORE UPDATE OF kind ON issues FOR EACH ROW WHEN NEW.kind != OLD.kind
BEGIN
  SELECT RAISE(ABORT, 'issues: kind is immutable');
END;

CREATE TRIGGER issues_parent_kind_guard_insert
BEFORE INSERT ON issues FOR EACH ROW WHEN
  (NEW.kind = 'epic' AND NEW.parent_id IS NOT NULL) OR
  (NEW.kind = 'task' AND NEW.parent_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM issues WHERE id = NEW.parent_id AND kind = 'epic'
  )) OR
  (NEW.kind = 'subtask' AND NOT EXISTS (
    SELECT 1 FROM issues WHERE id = NEW.parent_id AND kind = 'task'
  ))
BEGIN
  SELECT RAISE(ABORT, CASE
    WHEN NEW.kind = 'epic' THEN 'issues: epic parent_id must be NULL'
    WHEN NEW.kind = 'task' THEN 'issues: task parent_id must reference an epic or be NULL'
    ELSE 'issues: subtask parent_id must reference a task'
  END);
END;

CREATE TRIGGER issues_parent_kind_guard_update
BEFORE UPDATE OF parent_id ON issues FOR EACH ROW WHEN
  (NEW.kind = 'epic' AND NEW.parent_id IS NOT NULL) OR
  (NEW.kind = 'task' AND NEW.parent_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM issues WHERE id = NEW.parent_id AND kind = 'epic'
  )) OR
  (NEW.kind = 'subtask' AND NOT EXISTS (
    SELECT 1 FROM issues WHERE id = NEW.parent_id AND kind = 'task'
  ))
BEGIN
  SELECT RAISE(ABORT, CASE
    WHEN NEW.kind = 'epic' THEN 'issues: epic parent_id must be NULL'
    WHEN NEW.kind = 'task' THEN 'issues: task parent_id must reference an epic or be NULL'
    ELSE 'issues: subtask parent_id must reference a task'
  END);
END;

CREATE TRIGGER issues_sequence_scheduling_guard_insert
BEFORE INSERT ON issues FOR EACH ROW WHEN NEW.kind = 'task' AND (
  (NEW.parent_id IS NULL AND NEW.sequence IS NOT NULL) OR
  (EXISTS (SELECT 1 FROM issues WHERE id = NEW.parent_id AND kind = 'epic') AND (
    NOT EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id) OR
    EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id AND scheduling = 'sequential' AND NEW.sequence IS NULL) OR
    EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id AND scheduling = 'prioritised' AND NEW.sequence IS NOT NULL)
  ))
)
BEGIN
  SELECT RAISE(ABORT, CASE
    WHEN NEW.parent_id IS NULL THEN 'issues: unattached task must not have sequence'
    WHEN NOT EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id) THEN 'issues: task parent epic must have epic_metadata'
    WHEN EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id AND scheduling = 'sequential') THEN 'issues: task under sequential epic requires sequence'
    ELSE 'issues: task under prioritised epic must not have sequence'
  END);
END;

CREATE TRIGGER issues_sequence_scheduling_guard_update
BEFORE UPDATE OF parent_id, sequence ON issues FOR EACH ROW WHEN NEW.kind = 'task' AND (
  (NEW.parent_id IS NULL AND NEW.sequence IS NOT NULL) OR
  (EXISTS (SELECT 1 FROM issues WHERE id = NEW.parent_id AND kind = 'epic') AND (
    NOT EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id) OR
    EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id AND scheduling = 'sequential' AND NEW.sequence IS NULL) OR
    EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id AND scheduling = 'prioritised' AND NEW.sequence IS NOT NULL)
  ))
)
BEGIN
  SELECT RAISE(ABORT, CASE
    WHEN NEW.parent_id IS NULL THEN 'issues: unattached task must not have sequence'
    WHEN NOT EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id) THEN 'issues: task parent epic must have epic_metadata'
    WHEN EXISTS (SELECT 1 FROM epic_metadata WHERE issue_id = NEW.parent_id AND scheduling = 'sequential') THEN 'issues: task under sequential epic requires sequence'
    ELSE 'issues: task under prioritised epic must not have sequence'
  END);
END;

CREATE TRIGGER links_endpoint_scope_guard_insert
BEFORE INSERT ON links
FOR EACH ROW
WHEN NEW.from_type != 'issue' OR NEW.to_type != 'issue'
BEGIN
  SELECT RAISE(ABORT, 'links: endpoint types must be issue');
END;

CREATE TRIGGER links_from_ref_integrity_guard_insert
BEFORE INSERT ON links
FOR EACH ROW
WHEN NOT EXISTS (SELECT 1 FROM issues WHERE id = NEW.from_id)
BEGIN
  SELECT RAISE(ABORT, 'links: from endpoint must resolve to an existing row');
END;

CREATE TRIGGER links_relation_compatibility_guard_insert
BEFORE INSERT ON links
FOR EACH ROW
WHEN NEW.relation NOT IN (
  'relates_to','blocks','blocked_by','duplicates','duplicated_by',
  'supersedes','superseded_by','caused_by','causes',
  'discovered_from','discovered'
)
BEGIN
  SELECT RAISE(ABORT, 'links: relation/endpoint combination is not allowed');
END;

CREATE TRIGGER links_to_ref_integrity_guard_insert
BEFORE INSERT ON links
FOR EACH ROW
WHEN NOT EXISTS (SELECT 1 FROM issues WHERE id = NEW.to_id)
BEGIN
  SELECT RAISE(ABORT, 'links: to endpoint must resolve to an existing row');
END;

CREATE TRIGGER triage_events_epic_kind_guard_insert
BEFORE INSERT ON triage_events
FOR EACH ROW
WHEN NOT EXISTS (
  SELECT 1
  FROM issues
  WHERE id = NEW.epic_id AND kind = 'epic'
)
BEGIN
  SELECT RAISE(ABORT, 'triage_events: epic_id must reference an epic');
END;

CREATE VIEW issues_enriched AS
SELECT i.*,
  CASE (
    SELECT te.verdict FROM triage_events te
    WHERE te.issue_id = i.id ORDER BY te.created_at DESC LIMIT 1
  )
    WHEN 'RESUME' THEN 'resumed'
    WHEN 'BLOCK' THEN 'blocked'
    ELSE NULL
  END AS triage_status
FROM issues i;

INSERT INTO "workflows" VALUES ('epic-default','Epic default','epic',1,NULL);
INSERT INTO "workflows" VALUES ('task-default','Task default','task',1,NULL);
INSERT INTO "workflows" VALUES ('subtask-default','Subtask default','subtask',1,NULL);
INSERT INTO "workflow_states" VALUES ('subtask-default','todo','unstarted',1);
INSERT INTO "workflow_states" VALUES ('subtask-default','in_progress','started',2);
INSERT INTO "workflow_states" VALUES ('subtask-default','done','completed',3);
INSERT INTO "workflow_states" VALUES ('subtask-default','cancelled','cancelled',4);
INSERT INTO "workflow_states" VALUES ('task-default','todo','unstarted',1);
INSERT INTO "workflow_states" VALUES ('task-default','in_progress','started',2);
INSERT INTO "workflow_states" VALUES ('task-default','in_review','started',3);
INSERT INTO "workflow_states" VALUES ('task-default','done','completed',4);
INSERT INTO "workflow_states" VALUES ('task-default','cancelled','cancelled',5);
INSERT INTO "workflow_states" VALUES ('epic-default','todo','unstarted',1);
INSERT INTO "workflow_states" VALUES ('epic-default','in_progress','started',2);
INSERT INTO "workflow_states" VALUES ('epic-default','done','completed',3);
INSERT INTO "workflow_states" VALUES ('epic-default','cancelled','cancelled',4);
INSERT INTO "workflow_transitions" VALUES ('subtask-default','todo','in_progress');
INSERT INTO "workflow_transitions" VALUES ('subtask-default','in_progress','done');
INSERT INTO "workflow_transitions" VALUES ('subtask-default','todo','cancelled');
INSERT INTO "workflow_transitions" VALUES ('subtask-default','in_progress','cancelled');
INSERT INTO "workflow_transitions" VALUES ('subtask-default','done','cancelled');
INSERT INTO "workflow_transitions" VALUES ('task-default','todo','in_progress');
INSERT INTO "workflow_transitions" VALUES ('task-default','in_progress','in_review');
INSERT INTO "workflow_transitions" VALUES ('task-default','in_review','in_progress');
INSERT INTO "workflow_transitions" VALUES ('task-default','in_review','done');
INSERT INTO "workflow_transitions" VALUES ('task-default','todo','cancelled');
INSERT INTO "workflow_transitions" VALUES ('task-default','in_progress','cancelled');
INSERT INTO "workflow_transitions" VALUES ('task-default','in_review','cancelled');
INSERT INTO "workflow_transitions" VALUES ('task-default','done','cancelled');
INSERT INTO "workflow_transitions" VALUES ('epic-default','todo','in_progress');
INSERT INTO "workflow_transitions" VALUES ('epic-default','in_progress','done');
INSERT INTO "workflow_transitions" VALUES ('epic-default','todo','cancelled');
INSERT INTO "workflow_transitions" VALUES ('epic-default','in_progress','cancelled');
INSERT INTO "workflow_transitions" VALUES ('epic-default','done','cancelled');
