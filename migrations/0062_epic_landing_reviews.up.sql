CREATE TABLE epic_landing_reviews (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 approval_id TEXT NOT NULL,
 head TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('primary','separate','judge','rollback')),
 record_json TEXT NOT NULL CHECK(json_valid(record_json)),
 UNIQUE(epic_run_id, approval_id, head, kind)
);

CREATE TABLE epic_landing_review_answers (
 judge_id TEXT PRIMARY KEY REFERENCES epic_landing_reviews(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
