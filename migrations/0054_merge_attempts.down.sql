DROP TABLE automatic_merge_outcomes;
ALTER TABLE automatic_merge_intents RENAME TO old_automatic_merge_intents;
CREATE TABLE automatic_merge_intents (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id), head TEXT NOT NULL,
 record_json TEXT NOT NULL, UNIQUE(handoff_id,head)
);
INSERT INTO automatic_merge_intents SELECT * FROM old_automatic_merge_intents
 WHERE json_extract(record_json,'$.attempt_key') IS NULL ORDER BY rowid;
DROP TABLE old_automatic_merge_intents;
