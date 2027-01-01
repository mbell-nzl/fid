CREATE TABLE epic_run_repairs (
 id TEXT PRIMARY KEY REFERENCES issues(id),
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
CREATE INDEX epic_run_repairs_by_run ON epic_run_repairs(epic_run_id);
-- A clean update uses the same ordered attempt/observation ledger, without
-- a task or a hand-off. Keep existing receipt order when migrating.
CREATE TABLE epic_merge_attempts_new (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 task_id TEXT REFERENCES issues(id),
 handoff_id TEXT REFERENCES handoffs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json)),
 CHECK ((task_id IS NULL) = (handoff_id IS NULL)),
 UNIQUE(epic_run_id, task_id)
);
CREATE TABLE epic_merge_observations_new (
 id TEXT PRIMARY KEY,
 attempt_id TEXT NOT NULL UNIQUE REFERENCES epic_merge_attempts_new(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
INSERT INTO epic_merge_attempts_new SELECT * FROM epic_task_merge_attempts ORDER BY rowid;
INSERT INTO epic_merge_observations_new SELECT * FROM epic_task_merge_observations ORDER BY rowid;
DROP TABLE epic_task_merge_observations;
DROP TABLE epic_task_merge_attempts;
ALTER TABLE epic_merge_attempts_new RENAME TO epic_task_merge_attempts;
ALTER TABLE epic_merge_observations_new RENAME TO epic_task_merge_observations;
CREATE INDEX epic_task_merge_attempts_by_task ON epic_task_merge_attempts(task_id);
