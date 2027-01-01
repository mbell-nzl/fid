CREATE TABLE epic_run_stops (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
CREATE TABLE epic_run_stop_clears (
 id TEXT PRIMARY KEY,
 stop_id TEXT NOT NULL UNIQUE REFERENCES epic_run_stops(id),
 actor TEXT NOT NULL,
 reason TEXT NOT NULL,
 at TEXT NOT NULL
);
CREATE TABLE epic_check_path_returns (
 handoff_id TEXT PRIMARY KEY REFERENCES handoffs(id),
 task_id TEXT NOT NULL REFERENCES issues(id),
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json)),
 UNIQUE(task_id, epic_run_id)
);
