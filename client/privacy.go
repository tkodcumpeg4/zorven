package main

// Izinler ve kimliksiz telemetri: `zorven telemetry [status|on|crash|off|show|ask]`.
//
// Iki ayri secim vardir: cihaz ozellikleri (share_device_specs, hizmet verisi) ve tanilama duzeyi
// (telemetry). Ikisi de SORULMADAN kapalidir.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tkodcumpeg4/zorven/client/config"
	"github.com/tkodcumpeg4/zorven/client/i18n"
	"github.com/tkodcumpeg4/zorven/client/usage"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

// Testlerde degistirilir.
var (
	askIsTTY               = stdinIsTTY
	askIn        io.Reader = os.Stdin
	privilegedFn           = isAdmin
)

// sudoUser, komutu sudo ile calistiran kullanici (yoksa nil). Windows'ta yok.
func sudoUser() *user.User {
	name := os.Getenv("SUDO_USER")
	if runtime.GOOS == "windows" || name == "" || name == "root" || !privilegedFn() {
		return nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil
	}
	return u
}

// userChoicePaths, secimin yazilacagi/okunacagi kullanici ayar dosyalari: bu surecinki ve sudo ile
// calisiliyorsa asil kullanicinin dosyasi.
func userChoicePaths() []string {
	var out []string
	if p, err := config.Path(); err == nil {
		out = append(out, p)
	}
	if u := sudoUser(); u != nil {
		p := filepath.Join(u.HomeDir, ".config", "zorven", "config.json")
		if runtime.GOOS == "darwin" {
			p = filepath.Join(u.HomeDir, "Library", "Application Support", "zorven", "config.json")
		}
		if len(out) == 0 || out[0] != p {
			out = append(out, p)
		}
	}
	return out
}

// giveBackToSudoUser, sudo ile yazilan kullanici dosyasini kullaniciya geri verir (aksi halde root'a
// ait 0600 dosyayi kullanici okuyamaz).
func giveBackToSudoUser(path string) {
	u := sudoUser()
	if u == nil || !strings.HasPrefix(path, filepath.Clean(u.HomeDir)+string(filepath.Separator)) {
		return
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return
	}
	_ = os.Lchown(filepath.Dir(path), uid, gid)
	_ = os.Lchown(path, uid, gid)
}

// knownChoices, daha once verilmis secimler (kullanici dosyalari, yetki varsa sistem dosyasi).
func knownChoices() (share *bool, level telemetry.Level) {
	paths := userChoicePaths()
	if privilegedFn() {
		paths = append(paths, config.SystemPath())
	}
	for _, p := range paths {
		s, l := usage.ReadChoice(p)
		if share == nil {
			share = s
		}
		if level == telemetry.Unset {
			level = l
		}
	}
	return share, level
}

// saveChoices, secimi kullanici ayarina ve (yonetici/root ise) sistem servisi ayarina yazar.
func saveChoices(share *bool, level telemetry.Level) error {
	for _, p := range userChoicePaths() {
		if err := usage.WriteChoice(p, share, &level); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		giveBackToSudoUser(p)
	}
	if privilegedFn() {
		sp := config.SystemPath()
		if err := usage.WriteChoice(sp, share, &level); err != nil {
			return fmt.Errorf("%s: %w", sp, err)
		}
	}
	return nil
}

// inheritPrivacyChoices, servis kurulurken sistem ayarinda olmayan secimleri kullanicinin secimlerinden
// doldurur (sistemde zaten karar varsa dokunmaz). Degistiyse true.
func inheritPrivacyChoices(sys *config.Config) bool {
	changed := false
	for _, p := range userChoicePaths() {
		s, l := usage.ReadChoice(p)
		if sys.ShareDeviceSpecs == nil && s != nil {
			sys.ShareDeviceSpecs, changed = s, true
		}
		if sys.Telemetry == "" && l != telemetry.Unset {
			sys.Telemetry, changed = string(l), true
		}
	}
	return changed
}

// yesNoHint, dile gore kabul edilen kisa yanitlar (y/n her dilde calisir).
func yesNoHint() string {
	if i18n.Lang() == "tr" {
		return " [e/h]: "
	}
	return " [y/n]: "
}

// askPrivacy, eksik secimleri sorar. On secim yoktur: bos ya da taninmayan yanit HAYIR sayilir. Girdi
// biterse (yanit yok) ok=false doner ve hicbir sey yazilmaz.
func askPrivacy(in io.Reader, out io.Writer, share *bool, level telemetry.Level) (*bool, telemetry.Level, bool) {
	r := bufio.NewReader(in)
	read := func(prompt string) (string, bool) {
		fmt.Fprint(out, prompt)
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(out)
			return "", false
		}
		return strings.ToLower(strings.TrimSpace(line)), true
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, i18n.T("tel.ask.title"))
	fmt.Fprintln(out, i18n.T("tel.ask.info"))
	fmt.Fprintln(out, i18n.T("tel.ask.change", usage.PrivacyURL(i18n.Lang())))
	fmt.Fprintln(out)
	if share == nil {
		a, ok := read(i18n.T("tel.ask.specs") + yesNoHint())
		if !ok {
			return nil, telemetry.Unset, false
		}
		yes := false
		switch a {
		case "y", "yes", "e", "evet":
			yes = true
		}
		share = &yes
	}
	if level == telemetry.Unset {
		fmt.Fprintln(out, i18n.T("tel.ask.level"))
		fmt.Fprintln(out, "  1) "+i18n.T("tel.level.all"))
		fmt.Fprintln(out, "  2) "+i18n.T("tel.level.crash"))
		fmt.Fprintln(out, "  3) "+i18n.T("tel.level.off"))
		a, ok := read("[1/2/3]: ")
		if !ok {
			return nil, telemetry.Unset, false
		}
		switch a {
		case "1", "all":
			level = telemetry.All
		case "2", "crash":
			level = telemetry.Crash
		default:
			level = telemetry.Off
		}
	}
	return share, level, true
}

// runAsk: terminal yoksa sessizce cikar (CI/otomatik kurulum beklemez, izin vermis sayilmaz).
func runAsk(out io.Writer, again bool) error {
	if !askIsTTY() {
		return nil
	}
	share, level := knownChoices()
	if again {
		share, level = nil, telemetry.Unset
	}
	if share != nil && level != telemetry.Unset {
		fmt.Fprintln(out, i18n.T("tel.ask.done", specsText(share), levelText(level)))
		return nil
	}
	share, level, ok := askPrivacy(askIn, out, share, level)
	if !ok {
		return nil
	}
	if err := saveChoices(share, level); err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("tel.ask.saved", specsText(share), levelText(level)))
	// Calisan ajan varsa yeni secimi okusun (yoksa bir sey yapmaz).
	_, _ = reloadAgent(privilegedFn())
	return nil
}

func specsText(share *bool) string {
	if share == nil {
		return i18n.T("tel.unset")
	}
	return onOffText(*share)
}

func levelText(l telemetry.Level) string {
	switch l {
	case telemetry.All:
		return i18n.T("tel.level.all")
	case telemetry.Crash:
		return i18n.T("tel.level.crash")
	case telemetry.Off:
		return i18n.T("tel.level.off")
	}
	return i18n.T("tel.unset")
}

// privacyNotice, secim yapilmamis (var olan) kurulumlarda etkilesimli acilista BIR KEZ tek satir.
func privacyNotice(out io.Writer, rec *usage.Recorder, share *bool, level telemetry.Level) {
	if rec == nil || (share != nil && level != telemetry.Unset) || !rec.NoticeOnce("notice") {
		return
	}
	fmt.Fprintln(out, i18n.T("tel.notice"))
}

// startUsage, ajan calistiran sureclerde cokme yakalama, acilis sayaci ve gonderim dongusunu baslatir.
func startUsage(ctx context.Context, target usage.Target) {
	rec := usage.Default()
	if rec == nil {
		return
	}
	usage.Inc("start")
	go rec.Run(ctx, func() usage.Target { return target }, nil)
}

func newTelemetryCmd() *cobra.Command {
	var system bool
	recorder := func() *usage.Recorder { return usage.New(usage.AppCLI, version, system) }

	status := func(cmd *cobra.Command, _ []string) error {
		row := func(label, value string) { fmt.Fprintln(outW, padLabel(label, 30)+" "+value) }
		show := func(path, title string) {
			share, level := usage.ReadChoice(path)
			fmt.Fprintln(outW, title+" ("+path+")")
			row("  "+i18n.T("tel.lbl.specs"), specsText(share))
			row("  "+i18n.T("tel.lbl.level"), levelText(level))
		}
		if p, err := config.Path(); err == nil {
			show(p, i18n.T("set.scope.user"))
		}
		if sp := config.SystemPath(); fileReadable(sp) {
			show(sp, i18n.T("set.scope.system"))
		}
		st := recorder().Status()
		if st.LastTry != "" {
			row(i18n.T("tel.lbl.lasttry"), st.LastTry)
		}
		if usage.EnvDisabled() {
			fmt.Fprintln(outW, i18n.T("tel.envoff"))
		}
		fmt.Fprintln(outW, i18n.T("tel.help"))
		return nil
	}

	cmd := &cobra.Command{
		Use:          "telemetry",
		Short:        i18n.T("tel.cmd"),
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         status,
	}
	cmd.PersistentFlags().BoolVar(&system, "system", false, i18n.T("main.flag.system"))
	cmd.AddCommand(&cobra.Command{Use: "status", Short: i18n.T("tel.cmd.status"), Args: cobra.NoArgs, RunE: status})

	for _, c := range []struct{ name, level, key string }{
		{"on", "all", "tel.cmd.on"}, {"crash", "crash", "tel.cmd.crash"}, {"off", "off", "tel.cmd.off"},
	} {
		level, name := c.level, c.name
		cmd.AddCommand(&cobra.Command{Use: c.name, Short: i18n.T(c.key), Args: cobra.NoArgs, SilenceUsage: true,
			RunE: func(*cobra.Command, []string) error {
				if !system && privilegedFn() {
					// Yetkili calistirma (sudo/yonetici) kullanici ve servis ayarini BIRLIKTE degistirir.
					if err := saveChoices(nil, telemetry.Level(level)); err != nil {
						return err
					}
					fmt.Fprintln(outW, i18n.T("tel.lbl.level")+": "+levelText(telemetry.Level(level)))
					_, _ = reloadAgent(true)
				} else if err := mutateConfig(system, "telemetry", func(cf *config.Config) error { return cf.Set("telemetry", level) }, false); err != nil {
					return err
				}
				if level == "off" {
					recorder().Purge()
				}
				if !system && !privilegedFn() && systemConfigExists() {
					// Servisin ayari ayridir: kapattim deyip servisi gondermeye birakma.
					return errors.New(i18n.T("tel.svc.separate", elevatedCmd("zorven telemetry "+name)))
				}
				if usage.EnvDisabled() {
					fmt.Fprintln(outW, i18n.T("tel.envoff"))
				}
				return nil
			}})
	}

	cmd.AddCommand(&cobra.Command{Use: "show", Short: i18n.T("tel.cmd.show"), Args: cobra.NoArgs, SilenceUsage: true,
		RunE: func(*cobra.Command, []string) error {
			out, wouldSend := recorder().Preview()
			if !wouldSend {
				fmt.Fprintln(os.Stderr, i18n.T("tel.show.off"))
			}
			if out == "" {
				fmt.Fprintln(os.Stderr, i18n.T("tel.show.none"))
				return nil
			}
			fmt.Fprintln(outW, out)
			return nil
		}})

	var again bool
	ask := &cobra.Command{Use: "ask", Short: i18n.T("tel.cmd.ask"), Args: cobra.NoArgs, SilenceUsage: true,
		RunE: func(*cobra.Command, []string) error { return runAsk(outW, again) }}
	ask.Flags().BoolVar(&again, "again", false, i18n.T("tel.flag.again"))
	cmd.AddCommand(ask)
	return cmd
}

// systemConfigExists: bu makinede sistem servisi ayari var mi (okunamasa bile).
var systemConfigExists = func() bool {
	_, err := os.Stat(config.SystemPath())
	return err == nil || os.IsPermission(err)
}

// elevatedCmd, komutun yetkili bicimi (Windows'ta yonetici penceresi gerekir; metin bunu soyler).
func elevatedCmd(c string) string {
	if runtime.GOOS == "windows" {
		return c
	}
	return "sudo " + c
}

func fileReadable(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
