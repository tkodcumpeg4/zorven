-- 0170: hata bildirimi yazismasi. status artik open|in_progress|closed.
ALTER TABLE bug_reports ADD COLUMN IF NOT EXISTS updated_at timestamptz;
UPDATE bug_reports SET updated_at = created_at WHERE updated_at IS NULL;
ALTER TABLE bug_reports ALTER COLUMN updated_at SET DEFAULT now();
ALTER TABLE bug_reports ALTER COLUMN updated_at SET NOT NULL;
ALTER TABLE bug_reports ADD COLUMN IF NOT EXISTS reporter_seen_at timestamptz;
ALTER TABLE bug_reports ADD COLUMN IF NOT EXISTS admin_seen_at timestamptz;

CREATE TABLE IF NOT EXISTS bug_report_messages (
    id             text PRIMARY KEY,
    report_id      text NOT NULL REFERENCES bug_reports(id) ON DELETE CASCADE,
    author         text NOT NULL CHECK (author IN ('admin', 'reporter', 'system')),
    author_user_id text NOT NULL DEFAULT '',
    author_name    text NOT NULL DEFAULT '',
    body           text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 8000),
    internal       boolean NOT NULL DEFAULT false, -- yalniz yoneticiler gorur
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_bug_report_messages_report ON bug_report_messages(report_id, created_at);
CREATE INDEX IF NOT EXISTS idx_bug_reports_user ON bug_reports(user_id, updated_at DESC) WHERE user_id <> '';
