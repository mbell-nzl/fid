INSERT INTO workflow_states VALUES ('task-default','in_epic','started',6);
INSERT INTO workflow_transitions VALUES ('task-default','in_review','in_epic');
CREATE TABLE epic_task_merge_attempts (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json)),
 UNIQUE(epic_run_id, task_id)
);
CREATE INDEX epic_task_merge_attempts_by_task ON epic_task_merge_attempts(task_id);
CREATE TABLE epic_task_merge_observations (
 id TEXT PRIMARY KEY,
 attempt_id TEXT NOT NULL UNIQUE REFERENCES epic_task_merge_attempts(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
