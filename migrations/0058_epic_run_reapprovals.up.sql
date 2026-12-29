CREATE TABLE epic_run_reapprovals (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
CREATE INDEX epic_run_reapprovals_by_run ON epic_run_reapprovals(epic_run_id);
