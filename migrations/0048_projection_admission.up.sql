-- Local admission indexes, rebuilt from the canonical journal. The raw line
-- receipt lets freshness verify its checkpoint without decoding applied Events.
CREATE TABLE projection_event_ids (
    event_id TEXT PRIMARY KEY,
    event_hash TEXT NOT NULL,
    line_hash TEXT NOT NULL,
    line INTEGER NOT NULL,
    file TEXT NOT NULL,
    occurred_date TEXT NOT NULL
);
CREATE INDEX projection_event_file_tail ON projection_event_ids (file, line DESC);
CREATE TABLE projection_aggregates (
    type TEXT NOT NULL,
    id TEXT NOT NULL,
    sequence INTEGER NOT NULL,
    PRIMARY KEY (type, id)
);
CREATE TABLE projection_dates (
    date TEXT PRIMARY KEY,
    sequence INTEGER NOT NULL
);
