package i18n

// Izinler, cihaz ozellikleri ve kimliksiz telemetri metinleri.
var telemetryMessages = map[string][4]string{
	"tel.cmd": {
		"Tanılama verisi izni: durum, aç, kapat, ne gönderildiğini göster",
		"Diagnostics permission: status, turn on or off, show what is sent",
		"", ""},
	"tel.cmd.status": {"Seçimleri göster", "Show the current choices", "", ""},
	"tel.cmd.on": {
		"Kimliksiz kullanım ve çökme raporlarını aç",
		"Turn on anonymous usage and crash reports",
		"", ""},
	"tel.cmd.crash": {"Yalnızca çökme raporlarını gönder", "Send crash reports only", "", ""},
	"tel.cmd.off":   {"Hiçbir tanılama verisi gönderme", "Send no diagnostics", "", ""},
	"tel.cmd.show": {
		"Sıradaki raporun birebir JSON'unu göster (göndermez)",
		"Print the exact JSON of the next report (does not send)",
		"", ""},
	"tel.cmd.ask": {
		"İzin sorularını sor (kurulum betikleri için)",
		"Ask the permission questions (used by installers)",
		"", ""},
	"tel.flag.again": {
		"Daha önce yanıtlanmış olsa da yeniden sor",
		"Ask again even if already answered",
		"", ""},
	"tel.err.level": {
		"geçersiz tanılama düzeyi %q (off, crash, all)",
		"invalid diagnostics level %q (off, crash, all)",
		"", ""},
	"tel.unset":       {"seçilmedi", "not chosen", "", ""},
	"tel.level.all":   {"kullanım ve çökme raporları", "usage and crash reports", "", ""},
	"tel.level.crash": {"yalnızca çökme raporları", "crash reports only", "", ""},
	"tel.level.off":   {"gönderme", "do not send", "", ""},
	"tel.lbl.specs":   {"Cihaz özellikleri:", "Device specs:", "", ""},
	"tel.lbl.level":   {"Tanılama verisi:", "Diagnostics:", "", ""},
	"tel.lbl.lasttry": {"Son gönderim denemesi:", "Last send attempt:", "", ""},
	"tel.svc.separate": {
		"Kullanıcı ayarın değişti, ama arka plan servisinin ayarı ayrıdır ve değişmedi. Servis için yönetici olarak çalıştır: %s",
		"Your user setting was changed, but the background service has its own setting, which was not changed. For the service, run as administrator: %s",
		"",
		"",
	},
	"tel.envoff": {
		"DO_NOT_TRACK ya da ZORVEN_TELEMETRY=off ayarlı: tanılama verisi gönderilmez.",
		"DO_NOT_TRACK or ZORVEN_TELEMETRY=off is set: no diagnostics are sent.",
		"", ""},
	"tel.help": {
		"Değiştirmek için: zorven telemetry on|crash|off, zorven config set share_device_specs true|false",
		"To change: zorven telemetry on|crash|off, zorven config set share_device_specs true|false",
		"", ""},
	"tel.show.off": {
		"Şu an hiçbir şey gönderilmiyor. Tüm raporlara izin verilseydi gidecek olan:",
		"Nothing is being sent now. This is what would be sent if all reports were allowed:",
		"", ""},
	"tel.show.none": {
		"Gönderilecek bir rapor yok.",
		"There is no report to send.",
		"", ""},
	"tel.ask.title": {"Zorven izinleri", "Zorven permissions", "", ""},
	"tel.ask.info": {
		"Cihaz özellikleri (işletim sistemi, işlemci, bellek, disk, ekran kartı) panelde size ve kuruluşunuzda bu makineyi görebilen üyelere gösterilir.\nTanılama verisi kimliksizdir: sürüm, sayaçlar ve çökme izi. Ad, dosya yolu ya da içerik gitmez.",
		"Device specs (OS, processor, memory, disk, graphics) are shown in the dashboard to you and to members of your organization who can see this machine.\nDiagnostics are anonymous: version, counters and crash traces. No names, file paths or content.",
		"", ""},
	"tel.ask.change": {
		"Sonradan değiştirmek için: zorven settings. Gizlilik: %s",
		"Change later with: zorven settings. Privacy: %s",
		"", ""},
	"tel.ask.specs": {
		"Cihaz özellikleri panelde görünsün mü? (boş = hayır)",
		"Show device specs in the dashboard? (empty = no)",
		"", ""},
	"tel.ask.level": {
		"Kimliksiz tanılama verisi gönderilsin mi? (boş = gönderme)",
		"Send anonymous diagnostics? (empty = do not send)",
		"", ""},
	"tel.ask.saved": {
		"Kaydedildi. Cihaz özellikleri: %s, tanılama: %s",
		"Saved. Device specs: %s, diagnostics: %s",
		"", ""},
	"tel.ask.done": {
		"İzinler zaten seçilmiş (cihaz özellikleri: %s, tanılama: %s). Yeniden sormak için: zorven telemetry ask --again",
		"Permissions are already chosen (device specs: %s, diagnostics: %s). To be asked again: zorven telemetry ask --again",
		"", ""},
	"tel.notice": {
		"Cihaz özellikleri ve tanılama izni seçilmedi; hiçbiri gönderilmiyor. Seçmek için: zorven telemetry ask",
		"Device specs and diagnostics are not chosen yet; neither is sent. To choose: zorven telemetry ask",
		"", ""},
	"set.specs":        {"Cihaz özelliklerini panelde göster", "Show device specs in dashboard", "", ""},
	"set.telemetry":    {"Tanılama verisi", "Diagnostics", "", ""},
	"set.ok.specs":     {"Cihaz özellikleri: %s", "Device specs: %s", "", ""},
	"set.ok.telemetry": {"Tanılama verisi: %s", "Diagnostics: %s", "", ""},
	"set.hint.specs": {
		"İşletim sistemi, işlemci, bellek, disk ve ekran kartı; panelde size ve kuruluşunuzda bu makineyi görebilen üyelere.",
		"OS, processor, memory, disk and graphics; shown to you and to members of your organization who can see this machine.",
		"", ""},
	"set.hint.telemetry": {
		"Kimliksiz rapor. Ne gideceğini görmek için: zorven telemetry show",
		"Anonymous report. To see what is sent: zorven telemetry show",
		"", ""},
}

func init() {
	for k, v := range telemetryMessages {
		messages[k] = v
	}
}
