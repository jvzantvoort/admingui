-- Run index. The run directories (run.json) are the source of truth; this table can be
-- rebuilt from them with "admingui reindex".
CREATE TABLE runs (
  run_id       TEXT PRIMARY KEY,   -- UUIDv7: sorts by creation time
  project      TEXT NOT NULL,
  task         TEXT NOT NULL,
  state        TEXT NOT NULL,
  exit_code    INTEGER,
  error        TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,      -- fixed-width RFC 3339 UTC, sortable as text
  started_at   TEXT,
  ended_at     TEXT,
  duration_ms  INTEGER,
  run_dir      TEXT NOT NULL,
  artifact_dir TEXT NOT NULL DEFAULT '',
  parameters   TEXT NOT NULL DEFAULT '{}'  -- JSON; secrets already redacted
);
CREATE INDEX runs_task ON runs(project, task, run_id DESC);
CREATE INDEX runs_active ON runs(state) WHERE state IN ('QUEUED', 'RUNNING');
