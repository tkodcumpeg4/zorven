-- 0165 (acik surum): cihaz ozellikleri. Istemci yalniz kullanici izin verdiyse gonderir; izin geri alininca silinir.
ALTER TABLE clients ADD COLUMN IF NOT EXISTS specs jsonb;
ALTER TABLE clients ADD COLUMN IF NOT EXISTS specs_at timestamptz;
