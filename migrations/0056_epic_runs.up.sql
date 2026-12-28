CREATE TABLE epic_runs (
 id TEXT PRIMARY KEY,
 epic_id TEXT NOT NULL REFERENCES issues(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
CREATE INDEX epic_runs_by_epic ON epic_runs(epic_id);
CREATE TABLE epic_run_withdrawals (
 epic_run_id TEXT PRIMARY KEY REFERENCES epic_runs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
