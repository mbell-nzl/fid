ALTER TABLE epic_landing_review_answers RENAME TO old_epic_landing_review_answers;
ALTER TABLE epic_landing_reviews RENAME TO old_epic_landing_reviews;

CREATE TABLE epic_landing_reviews (
 id TEXT PRIMARY KEY,
 epic_run_id TEXT NOT NULL REFERENCES epic_runs(id),
 approval_id TEXT NOT NULL,
 head TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('primary','separate','judge','rollback')),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
CREATE UNIQUE INDEX epic_landing_review_binding_kind ON epic_landing_reviews (
 epic_run_id, approval_id, head, json_extract(record_json,'$.landing.base'), json_extract(record_json,'$.landing.tree'), kind
);
INSERT INTO epic_landing_reviews SELECT * FROM old_epic_landing_reviews ORDER BY rowid;

CREATE TABLE epic_landing_review_answers (
 judge_id TEXT PRIMARY KEY REFERENCES epic_landing_reviews(id),
 record_json TEXT NOT NULL CHECK(json_valid(record_json))
);
INSERT INTO epic_landing_review_answers SELECT * FROM old_epic_landing_review_answers;
DROP TABLE old_epic_landing_review_answers;
DROP TABLE old_epic_landing_reviews;
