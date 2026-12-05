CREATE TABLE projection_files (
    file TEXT PRIMARY KEY,
    size INTEGER NOT NULL,
    mtime_ns INTEGER NOT NULL,
    applied_bytes INTEGER NOT NULL CHECK (applied_bytes >= 0),
    digest TEXT NOT NULL,
    recorded_at_ns INTEGER NOT NULL
);

CREATE TABLE projection_validation (
    key TEXT PRIMARY KEY CHECK (key = 'default'),
    vcs_revision TEXT NOT NULL,
    vcs_modified INTEGER NOT NULL CHECK (vcs_modified IN (0, 1))
);
