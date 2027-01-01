-- 0168: hata bildirimleri (site, panel, CLI, masaustu). Herkese acik uc yazar; platform yoneticisi listeler/kapatir.
-- tenant_id ve user_id yalniz bilgi amaclidir (FK yok): kiraci silinse de bildirim kalir.
CREATE TABLE IF NOT EXISTS bug_reports (
    id           text PRIMARY KEY,
    title        text NOT NULL,
    description  text NOT NULL,
    email        text NOT NULL DEFAULT '',
    source       text NOT NULL, -- site|panel|cli|desktop
    version      text NOT NULL DEFAULT '',
    platform     text NOT NULL DEFAULT '',
    page         text NOT NULL DEFAULT '',
    diagnostics  text NOT NULL DEFAULT '',
    tenant_id    text NOT NULL DEFAULT '',
    user_id      text NOT NULL DEFAULT '',
    user_email   text NOT NULL DEFAULT '',
    ip           text NOT NULL DEFAULT '',
    user_agent   text NOT NULL DEFAULT '',
    status       text NOT NULL DEFAULT 'open', -- open|closed
    created_at   timestamptz NOT NULL DEFAULT now(),
    closed_at    timestamptz,
    closed_by    text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_bug_reports_status ON bug_reports(status, created_at DESC);
