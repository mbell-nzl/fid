-- Once a repair or clean update has been recorded, fix forward. Dropping
-- the repair association would expose its issue row as ordinary work.
CREATE TEMP TABLE epic_update_downgrade_guard (records INTEGER CHECK(records=0));
INSERT INTO epic_update_downgrade_guard SELECT count(*) FROM epic_run_repairs;
DROP TABLE epic_update_downgrade_guard;
CREATE TABLE epic_merge_attempts_old (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json)),
 UNIQUE(epic_run_id, task_id)
);
CREATE TABLE epic_merge_observations_old (
 id TEXT PRIMARY KEY,
 attempt_id TEXT NOT NULL UNIQUE REFERENCES epic_merge_attempts_old(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
INSERT INTO epic_merge_attempts_old SELECT * FROM epic_task_merge_attempts ORDER BY rowid;
INSERT INTO epic_merge_observations_old SELECT * FROM epic_task_merge_observations ORDER BY rowid;
DROP TABLE epic_task_merge_observations;
DROP TABLE epic_task_merge_attempts;
ALTER TABLE epic_merge_attempts_old RENAME TO epic_task_merge_attempts;
ALTER TABLE epic_merge_observations_old RENAME TO epic_task_merge_observations;
CREATE INDEX epic_task_merge_attempts_by_task ON epic_task_merge_attempts(task_id);
DROP TABLE epic_run_repairs;
