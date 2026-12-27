-- Intent IDs remain stable. Only historical intents have the old natural key.
ALTER TABLE automatic_merge_intents RENAME TO old_automatic_merge_intents;
CREATE TABLE automatic_merge_intents (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id), head TEXT NOT NULL,
 record_json TEXT NOT NULL
);
INSERT INTO automatic_merge_intents SELECT * FROM old_automatic_merge_intents ORDER BY rowid;
DROP TABLE old_automatic_merge_intents;
CREATE UNIQUE INDEX automatic_merge_legacy_key ON automatic_merge_intents(handoff_id,head)
 WHERE json_extract(record_json,'$.attempt_key') IS NULL;
CREATE UNIQUE INDEX automatic_merge_attempt_key ON automatic_merge_intents(json_extract(record_json,'$.attempt_key'))
 WHERE json_extract(record_json,'$.attempt_key') IS NOT NULL;
CREATE INDEX automatic_merge_by_handoff ON automatic_merge_intents(handoff_id,head);
CREATE TABLE automatic_merge_outcomes (
 id TEXT PRIMARY KEY, intent_id TEXT NOT NULL REFERENCES automatic_merge_intents(id),
 outcome TEXT NOT NULL CHECK(outcome IN ('merged','refused','unknown')),
 merge_commit TEXT NOT NULL, actor TEXT NOT NULL, at TEXT NOT NULL,
 UNIQUE(intent_id,outcome)
);
