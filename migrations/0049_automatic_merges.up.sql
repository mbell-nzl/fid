CREATE TABLE automatic_merge_intents (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES issues(id),
 handoff_id TEXT NOT NULL REFERENCES handoffs(id), head TEXT NOT NULL,
 record_json TEXT NOT NULL, UNIQUE(handoff_id,head)
);
-- Derived from ci.result-recorded, never caller-supplied Effects.
CREATE TABLE automatic_merge_stops (
 ci_id TEXT PRIMARY KEY REFERENCES ci_results(id), merge_id TEXT NOT NULL REFERENCES merge_observations(id)
);
CREATE TABLE automatic_merge_clears (
 id TEXT PRIMARY KEY, stop_id TEXT NOT NULL UNIQUE REFERENCES automatic_merge_stops(ci_id),
 actor TEXT NOT NULL, reason TEXT NOT NULL, at TEXT NOT NULL
);
