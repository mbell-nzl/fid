CREATE TABLE ci_rework_returns (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL UNIQUE REFERENCES handoffs(id),
 hold_id TEXT NOT NULL REFERENCES holds(id),
 record_json TEXT NOT NULL
);
CREATE UNIQUE INDEX ci_rework_observation ON ci_rework_returns(
 task_id, json_extract(record_json,'$.head'), json_extract(record_json,'$.run_id'),
 json_extract(record_json,'$.attempt'), json_extract(record_json,'$.check')
);
