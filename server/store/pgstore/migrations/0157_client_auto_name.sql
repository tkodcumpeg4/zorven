-- Istemci adi otomatik mi verildi: ad verilmeden olusturulan istemci rastgele bir adla baslar ve ilk baglantida
-- bilgisayarin adini alir (yalniz bir kez, tuneli yokken). Elle verilen ya da degistirilen ad otomatik sayilmaz.
ALTER TABLE clients ADD COLUMN IF NOT EXISTS name_auto boolean NOT NULL DEFAULT false;
