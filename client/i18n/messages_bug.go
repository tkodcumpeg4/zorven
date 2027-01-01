package i18n

// bugMessages: "zorven bug" (bug.go), ortak gonderici (client/bugreport) metinleri
// ({tr, en, ja, zh}).
var bugMessages = map[string][4]string{
	"bug.cmd":           {"Zorven ekibine hata bildirir", "Report a bug to the Zorven team", "", ""},
	"bug.long":          {"Hata bildirimi gönderir. Terminalde başlık, açıklama ve isteğe bağlı e-posta sorulur; teknik bilgiler yalnızca gösterilip onaylarsanız eklenir. Betiklerde --yes ile --title ve --description verin.", "Send a bug report. In a terminal you are asked for a title, a description and an optional e-mail; technical details are attached only after they are shown to you and you agree. In scripts, pass --yes with --title and --description.", "", ""},
	"bug.flag.title":    {"başlık (3-160 karakter)", "title (3-160 characters)", "", ""},
	"bug.flag.desc":     {"açıklama (10-8000 karakter)", "description (10-8000 characters)", "", ""},
	"bug.flag.email":    {"yanıt için e-posta (isteğe bağlı)", "e-mail address for a reply (optional)", "", ""},
	"bug.flag.diag":     {"teknik bilgileri sormadan ekle", "attach technical details without asking", "", ""},
	"bug.flag.yes":      {"soru sorma (--title ve --description gerekir)", "do not prompt (requires --title and --description)", "", ""},
	"bug.flag.insecure": {"TLS olmadan bağlan (yalnızca yerel geliştirme)", "connect without TLS (local development only)", "", ""},
	"bug.flag.server":   {"sunucu adresi (ör. zorven.app:443)", "server address (e.g. zorven.app:443)", "", ""},

	"bug.prompt.title":  {"Başlık: ", "Title: ", "", ""},
	"bug.prompt.desc":   {"Açıklama (ne yaptınız, ne bekliyordunuz, ne oldu). Bitirmek için boş satır bırakın:", "Description (what you did, what you expected, what happened). Finish with an empty line:", "", ""},
	"bug.prompt.email":  {"E-posta (isteğe bağlı, boş geçebilirsiniz): ", "E-mail (optional, press Enter to skip): ", "", ""},
	"bug.diag.header":   {"Eklenebilecek teknik bilgiler:", "Technical details that can be attached:", "", ""},
	"bug.prompt.attach": {"Bunlar eklensin mi? [y/N] ", "Attach these? [y/N] ", "", ""},
	"bug.sent":          {"Hata bildiriminiz gönderildi. Rapor numarası: %s", "Your bug report was sent. Report id: %s", "", ""},

	"bug.err.missing":         {"etkileşimsiz kipte --title ve --description zorunludur", "--title and --description are required in non-interactive mode", "", ""},
	"bug.err.aborted":         {"girdi tamamlanmadı, hiçbir şey gönderilmedi", "input ended early, nothing was sent", "", ""},
	"bug.err.title_len":       {"başlık %d ile %d karakter arasında olmalı", "the title must be between %d and %d characters", "", ""},
	"bug.err.description_len": {"açıklama %d ile %d karakter arasında olmalı", "the description must be between %d and %d characters", "", ""},
	"bug.err.email":           {"e-posta adresi geçersiz", "the e-mail address is not valid", "", ""},
	"bug.err.invalid":         {"bildirim geçersiz", "the report is not valid", "", ""},
	"bug.err.server_field":    {"sunucu %s alanını kabul etmedi: %s", "the server rejected the %s field: %s", "", ""},
	"bug.err.rate":            {"çok fazla bildirim gönderildi; lütfen daha sonra yeniden deneyin", "too many reports were sent; please try again later", "", ""},
	"bug.err.network":         {"sunucuya ulaşılamadı, bildirim gönderilemedi", "could not reach the server, the report was not sent", "", ""},
	"bug.err.http":            {"bildirim gönderilemedi (HTTP %d)", "the report could not be sent (HTTP %d)", "", ""},
	"bug.err.bad_response":    {"sunucudan beklenmeyen bir yanıt geldi", "the server sent an unexpected response", "", ""},

	"bug.field.title":       {"başlık", "title", "", ""},
	"bug.field.description": {"açıklama", "description", "", ""},
	"bug.field.email":       {"e-posta", "e-mail", "", ""},
	"bug.field.other":       {"gönderilen", "submitted", "", ""},
}

func init() {
	for k, v := range bugMessages {
		messages[k] = v
	}
}
