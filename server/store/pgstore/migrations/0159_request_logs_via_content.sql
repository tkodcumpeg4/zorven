-- Istek, kiraci adinin icerik alanindaki karsiligindan (ZORVEN_TUNNEL_DOMAIN, ornek foo.zorven.dev) mi geldi.
-- hostname sutunu her zaman kayitli (platform alani) adi tasir; bu sutun hangi alan adinin gercekten
-- kullanildigini olcer (platform alanindaki adlari emekliye ayirma karari). Sabit varsayilan: tablo yeniden yazilmaz.
ALTER TABLE request_logs ADD COLUMN IF NOT EXISTS via_content boolean NOT NULL DEFAULT false;
