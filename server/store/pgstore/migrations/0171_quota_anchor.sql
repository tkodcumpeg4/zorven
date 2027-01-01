-- 0171: kurulusa ozel kota donemi. Donem takvim ayi degil, capanin ayin gununde baslar.
-- tenant_bandwidth.period yeni satirlarda "YYYY-MM-DD" (donem baslangici); eski "YYYY-MM" satirlari
-- gecmis olarak kalir.

-- store.QuotaPeriod'un SQL karsiligi. YALNIZ asagidaki gecis tohumu (ve esitligi denetleyen test)
-- icindir; uygulama kodu anahtari Go'da uretir.
CREATE OR REPLACE FUNCTION quota_period_key(anchor timestamptz, at timestamptz) RETURNS text
LANGUAGE sql STABLE AS $$
    WITH p AS (
        SELECT extract(day FROM anchor AT TIME ZONE 'UTC')::int AS d,
               (at AT TIME ZONE 'UTC')::date                    AS today,
               date_trunc('month', at AT TIME ZONE 'UTC')::date AS m0
    ), c AS (
        SELECT d, today, (m0 - interval '1 month')::date AS m1,
               m0 + (LEAST(d, extract(day FROM m0 + interval '1 month' - interval '1 day')::int) - 1) AS s0
        FROM p
    )
    SELECT to_char(CASE WHEN s0 <= today THEN s0
                        ELSE m1 + (LEAST(d, extract(day FROM m1 + interval '1 month' - interval '1 day')::int) - 1)
                   END, 'YYYY-MM-DD')
    FROM c
$$;

-- Sutun, geri doldurma ve gecis tohumu yalniz sutun YOKKEN calisir: dosya sonradan yeniden
-- calistirilirsa bayat takvim ayi sayaclari yeni bir doneme kopyalanmaz.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_schema = current_schema() AND table_name = 'subscriptions'
                 AND column_name = 'quota_anchor_at') THEN
        RETURN;
    END IF;

    ALTER TABLE subscriptions ADD COLUMN quota_anchor_at timestamptz;
    UPDATE subscriptions SET quota_anchor_at = created_at;
    ALTER TABLE subscriptions ALTER COLUMN quota_anchor_at SET NOT NULL;

    -- Gecis: simdiki donem satiri yoksa icinde bulunulan takvim ayinin sayaclariyla olusturulur.
    INSERT INTO tenant_bandwidth (tenant_id, period, bytes_in, bytes_out, updated_at)
    SELECT t.id, quota_period_key(COALESCE(s.quota_anchor_at, t.created_at), now()),
           b.bytes_in, b.bytes_out, b.updated_at
    FROM tenants t
    LEFT JOIN subscriptions s ON s.tenant_id = t.id
    JOIN tenant_bandwidth b ON b.tenant_id = t.id AND b.period = to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM')
    ON CONFLICT (tenant_id, period) DO NOTHING;
END
$$;

-- Capa kurali tek yerde (aboneligi yazan her yol buradan gecer): plan kimligi degisince capa = simdi.
-- Yeni satirda capa verilmemisse: Free satiri "satirsiz" durumla ayni plandir (capa = kurulus tarihi);
-- baska bir planla acilan satir plan degisimidir (capa = simdi).
CREATE OR REPLACE FUNCTION subscriptions_quota_anchor() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.quota_anchor_at IS NULL THEN
            IF NEW.plan = 'free' THEN
                NEW.quota_anchor_at := COALESCE((SELECT created_at FROM tenants WHERE id = NEW.tenant_id), now());
            ELSE
                NEW.quota_anchor_at := now();
            END IF;
        END IF;
    ELSIF NEW.plan IS DISTINCT FROM OLD.plan THEN
        NEW.quota_anchor_at := now();
    END IF;
    RETURN NEW;
END
$$;

DROP TRIGGER IF EXISTS trg_subscriptions_quota_anchor ON subscriptions;
CREATE TRIGGER trg_subscriptions_quota_anchor
    BEFORE INSERT OR UPDATE ON subscriptions
    FOR EACH ROW EXECUTE FUNCTION subscriptions_quota_anchor();
