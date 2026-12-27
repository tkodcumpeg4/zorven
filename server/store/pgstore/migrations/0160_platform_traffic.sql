-- 0160 (acik surum): yalniz request_logs.client_id (istegi karsilayan istemci). Platform trafik dokumu tablosu acikta yoktur.
ALTER TABLE request_logs ADD COLUMN IF NOT EXISTS client_id text NOT NULL DEFAULT '';
