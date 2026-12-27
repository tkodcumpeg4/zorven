package ingress

import (
	"net/http"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/botguard"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Ziyaretcinin gordugu sayfalarin (uyari ara-sayfasi, askiya alindi, bildirim sonucu, hata) metinleri: tr, en, ja, zh.
// Dil Accept-Language'dan secilir; dordunden biri yoksa Ingilizce. JSON yanitlari ve gunlukler cevrilmez.

func visitorLang(r *http.Request) string { return botguard.PickLang(r) }

// text4, bir metnin dort dili.
type text4 struct{ tr, en, ja, zh string }

func (t text4) in(lang string) string {
	// Bos sutun (acik surumde ja/zh) Ingilizceye duser.
	switch {
	case lang == "tr":
		return t.tr
	case lang == "ja" && t.ja != "":
		return t.ja
	case lang == "zh" && t.zh != "":
		return t.zh
	}
	return t.en
}

// pageTexts4, sablondaki {{T:ad}} yer tutucularinin metinleri. Sabittir (HTML icerebilir); degisken deger buraya girmez.
var pageTexts4 = map[string]text4{
	"warnTitle":   {"Uyarı", "Warning", "", ""},
	"warnHeading": {"Devam etmeden önce", "Before you continue", "", ""},
	"warnIntro": {
		`Erişmek üzere olduğunuz adres <span class="host">{{HOST}}</span>, bir kullanıcı tarafından Zorven üzerinden paylaşılan bir bağlantıdır.`,
		`You are about to open <span class="host">{{HOST}}</span>, a link that a user shares through Zorven.`,
		"",
		"",
	},
	"warnBody": {
		`Bu içerik <strong>Zorven tarafından doğrulanmamıştır</strong>. Bu sayfaya şifre, kredi kartı, kimlik veya başka kişisel/finansal bilgilerinizi yalnızca site sahibine <strong>güveniyorsanız</strong> girin.`,
		`This content has <strong>not been verified by Zorven</strong>. Enter passwords, card numbers, ID details or other personal or financial information here only if you <strong>trust the site owner</strong>.`,
		"",
		"",
	},
	"warnGo":      {"Anladım, devam et", "I understand, continue", "", ""},
	"warnFoot":    {"Bu uyarı ücretsiz Zorven bağlantılarında bir kez gösterilir.", "This notice is shown once on free Zorven links.", "", ""},
	"repOpen":     {"Bu siteyi bildir", "Report this site", "", ""},
	"repWhy":      {"Neden bildiriyorsunuz?", "Why are you reporting it?", "", ""},
	"repPhishing": {"Kimlik avı (phishing)", "Phishing", "", ""},
	"repMalware":  {"Kötü amaçlı yazılım", "Malware", "", ""},
	"repScam":     {"Dolandırıcılık", "Scam or fraud", "", ""},
	"repIllegal":  {"Yasa dışı içerik", "Illegal content", "", ""},
	"repOther":    {"Diğer", "Other", "", ""},
	"repDetail":   {"Ayrıntı (isteğe bağlı)", "Details (optional)", "", ""},
	"repDetailPh": {"Ne gördünüz?", "What did you see?", "", ""},
	"repNote":     {"Kötüye kullanımı önlemek için bildirimle birlikte IP adresiniz ve tarayıcı bilgileriniz kaydedilir.", "To prevent abuse, your IP address and browser details are stored with the report.", "", ""},
	"repSend":     {"Bildirimi gönder", "Send report", "", ""},
	"suspTitle":   {"Askıya alındı", "Suspended", "", ""},
	"suspHeading": {"Bu bağlantı askıya alındı", "This link has been suspended", "", ""},
	"suspBody":    {"Bu Zorven bağlantısı, kötüye kullanım politikası gereği erişime kapatılmıştır.", "This Zorven link has been closed under our abuse policy.", "", ""},
	"suspContact": {"Bir hata olduğunu düşünüyorsanız <strong>abuse@zorven.app</strong> adresiyle iletişime geçin.", "If you think this is a mistake, write to <strong>abuse@zorven.app</strong>.", "", ""},
}

// localizePage, sablondaki {{T:ad}} ve {{LANG}} yer tutucularini doldurur.
func localizePage(tpl, lang string) string {
	pairs := make([]string, 0, len(pageTexts4)*2+2)
	for k, t := range pageTexts4 {
		pairs = append(pairs, "{{T:"+k+"}}", t.in(lang))
	}
	return strings.NewReplacer(append(pairs, "{{LANG}}", lang)...).Replace(tpl)
}

// Bildirim sonucu sayfasi (reportPage). %s: abuse e-posta adresi.
type reportText struct{ title, msg text4 }

var (
	repLater       = text4{"Lütfen daha sonra tekrar deneyin ya da %s adresine yazın.", "Please try again later or write to %s.", "", ""}
	repUnavailable = reportText{text4{"Bildirim şu an alınamıyor", "Reports are unavailable right now", "", ""}, repLater}
	repFailed      = reportText{text4{"Bildirim kaydedilemedi", "The report could not be saved", "", ""}, repLater}
	repReceived    = reportText{text4{"Bildiriminiz alındı", "Report received", "", ""}, text4{"Teşekkürler. Bildiriminiz Zorven ekibi tarafından incelenecek.", "Thank you. The Zorven team will review your report.", "", ""}}
	repTooMany     = reportText{text4{"Çok fazla bildirim", "Too many reports", "", ""}, text4{"Kısa sürede çok fazla bildirim gönderdiniz. Lütfen daha sonra tekrar deneyin.", "You sent too many reports in a short time. Please try again later.", "", ""}}
	repDuplicate   = reportText{text4{"Bildiriminiz zaten alındı", "Already reported", "", ""}, text4{"Bu adresi daha önce bildirdiniz; inceleniyor.", "You have already reported this address; it is under review.", "", ""}}
	repBack        = text4{"Geri dön", "Go back", "", ""}
)

// errorTexts, writeError'a verilen (JSON'da ve gunlukte degismeden kalan) metnin sayfadaki karsiligi. Anahtardaki ve
// cevirideki %s degisken parcadir (IP, ad, istek kimligi).
var errorTexts = map[string]text4{
	"Tunelin istemcisi su anda bagli degil.":                                      {"Tünelin istemcisi şu anda bağlı değil. Site sahibinin bilgisayarı kapalı ya da çevrimdışı olabilir.", "The computer behind this address is not connected right now. It may be turned off or offline.", "", ""},
	"Bu hostname hicbir tunele bagli degil: %s":                                   {"Bu adres hiçbir tünele bağlı değil: %s", "This address is not connected to any tunnel: %s", "", ""},
	"Bu gecici tunelin suresi doldu.":                                             {"Bu geçici tünelin süresi doldu.", "This temporary tunnel has expired.", "", ""},
	"Bu tunel su anda pasif.":                                                     {"Bu tünel şu anda kapalı.", "This tunnel is turned off.", "", ""},
	"Bu adres artik kullanilmiyor.":                                               {"Bu adres artık kullanılmıyor.", "This address is no longer in use.", "", ""},
	"Bu adres artik kullanilmiyor. Yeni adres: %s":                                {"Bu adres artık kullanılmıyor. Yeni adres: %s", "This address is no longer in use. New address: %s", "", ""},
	"Bu tunel istemci sertifikasi (mTLS) gerektirir.":                             {"Bu tünel istemci sertifikası (mTLS) gerektirir.", "This tunnel requires a client certificate (mTLS).", "", ""},
	"Bu kaynak istemci sertifikası (mTLS) gerektirir.":                            {"Bu kaynak istemci sertifikası (mTLS) gerektirir.", "This resource requires a client certificate (mTLS).", "", ""},
	"Erişim engellendi: IP adresiniz (%s) bu tünelin izin listesinde bulunmuyor.": {"Erişim engellendi: IP adresiniz (%s) bu tünelin izin listesinde bulunmuyor.", "Access denied: your IP address (%s) is not on this tunnel's allow list.", "", ""},
	"Erişim engellendi.":                                                          {"Erişim engellendi.", "Access denied.", "", ""},
	"Erişim policy tarafından engellendi.":                                        {"Erişim, site sahibinin kuralları gereği engellendi.", "Access was denied by the site owner's rules.", "", ""},
	"Bu bölgeden erişime izin verilmiyor. Istek kimligi: %s":                      {"Bu bölgeden erişime izin verilmiyor. İstek kimliği: %s", "Access from your region is not allowed. Request ID: %s", "", ""},
	secDeniedMessage:                                                                 {secDeniedMessage, "The request was blocked by the security policy.", "", ""},
	secDeniedMessage + " Istek kimligi: %s":                                          {secDeniedMessage + " İstek kimliği: %s", "The request was blocked by the security policy. Request ID: %s", "", ""},
	"İstek hız sınırı aşıldı. Lütfen sonra tekrar deneyin.":                          errRate,
	"İstek hızı sınırı aşıldı. Lütfen sonra tekrar deneyin.":                         errRate,
	"Bu tunel icin istek hizi siniri asildi.":                                        errRate,
	"Cok fazla basarisiz giris denemesi. Lutfen sonra tekrar deneyin.":               {"Çok fazla başarısız giriş denemesi. Lütfen sonra tekrar deneyin.", "Too many failed sign-in attempts. Please try again later.", "", ""},
	"Sunucu su an yogun. Lutfen biraz sonra tekrar deneyin.":                         {"Sunucu şu an yoğun. Lütfen biraz sonra tekrar deneyin.", "The server is busy right now. Please try again shortly.", "", ""},
	"Bu tunel parola korumalidir.":                                                   {"Bu tünel parola korumalıdır.", "This tunnel is password protected.", "", ""},
	"Bu tunel OAuth ile korunmaktadir; once tarayicidan giris yapin.":                {"Bu tünele erişmek için önce tarayıcıdan giriş yapın.", "Sign in from your browser to open this tunnel.", "", ""},
	"Erisim reddedildi: hesabiniz (%s) bu tunele erisim yetkisine sahip degil.":      {"Erişim reddedildi: hesabınız (%s) bu tünele erişim yetkisine sahip değil.", "Access denied: your account (%s) is not allowed to open this tunnel.", "", ""},
	"Istemci eszamanli istek sinirina ulasti, lutfen tekrar deneyin.":                {"Çok fazla eşzamanlı istek var, lütfen tekrar deneyin.", "Too many requests at the same time. Please try again.", "", ""},
	"Istek istemciye iletilemedi.":                                                   errForward,
	"Istek govdesi iletilemedi.":                                                     errForward,
	"Istemci zamaninda yanit vermedi.":                                               {"Site zamanında yanıt vermedi.", "The site did not respond in time.", "", ""},
	"Istek govdesi zamaninda gonderilmedi.":                                          {"İstek zamanında tamamlanmadı.", "The request was not completed in time.", "", ""},
	"Istek govdesi 32 MB sinirini asiyor.":                                           {"Gönderilen veri 32 MB sınırını aşıyor.", "The upload is larger than the 32 MB limit.", "", ""},
	"Bu baglanti istenen host icin kurulmadi; yeni bir baglanti ile tekrar deneyin.": {"Bağlantı bu adres için kurulmamış; sayfayı yenileyip tekrar deneyin.", "This connection was not made for this address. Reload the page and try again.", "", ""},
	"Bulunamadı.": errMissing,
	"Bulunamadi.": errMissing,
	"Gecersiz ya da suresi dolmus istek jetonu. Sayfayi yenileyin.": {"Sayfanın süresi doldu. Yenileyip tekrar deneyin.", "This page has expired. Reload it and try again.", "", ""},
	"Gecersiz istek kaynagi.": errInvalid,
	"Gecersiz form.":          errInvalid,
	"Gecersiz istek.":         errInvalid,
}

var (
	errRate    = text4{"Çok fazla istek gönderildi. Lütfen biraz sonra tekrar deneyin.", "Too many requests. Please try again shortly.", "", ""}
	errForward = text4{"İstek siteye iletilemedi. Lütfen tekrar deneyin.", "The request could not reach the site. Please try again.", "", ""}
	errMissing = text4{"Sayfa bulunamadı.", "Page not found.", "", ""}
	errInvalid = text4{"Geçersiz istek.", "Invalid request.", "", ""}
	errLocal   = text4{"Adresin arkasındaki servise ulaşılamadı. Site sahibi servisin çalıştığını kontrol etmeli.", "The service behind this address could not be reached. The site owner should check that it is running.", "", ""}
)

// errorTextFor, hata sayfasinda gosterilecek metni (ve varsa teknik ayrintiyi) doner. Karsiligi olmayan metin oldugu
// gibi kalir: politika ve webhook iletilerini kiraci kendisi yazar, cevrilmez.
func errorTextFor(lang, code, msg string) (text, detail string) {
	if t, ok := errorTexts[msg]; ok {
		return t.in(lang), ""
	}
	for k, t := range errorTexts {
		pre, post, has := strings.Cut(k, "%s")
		if has && len(msg) >= len(pre)+len(post) && strings.HasPrefix(msg, pre) && strings.HasSuffix(msg, post) {
			return strings.Replace(t.in(lang), "%s", msg[len(pre):len(msg)-len(post)], 1), ""
		}
	}
	if code == protocol.CodeLocalUnreachable { // ajanin teknik iletisi: ziyaretciye aciklama, sahibine ayrinti
		return errLocal.in(lang), msg
	}
	return msg, ""
}
