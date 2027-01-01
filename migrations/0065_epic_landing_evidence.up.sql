CREATE TABLE epic_landing_evidence (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 record_json TEXT NOT NULL
);
CREATE INDEX epic_landing_evidence_run ON epic_landing_evidence(epic_run_id);
