//go:build linux

package agent

import (
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/tkodcumpeg4/zorven/client/i18n"
)

// GNOME (Mutter) Wayland ekran yakalama ve girdi.
//
// Oturum veri yolunda org.gnome.Mutter.RemoteDesktop + org.gnome.Mutter.ScreenCast: monitor basina bir PipeWire
// akisi (imlec goruntuye gomulu), girdi ayni oturumdan (NotifyPointer*/NotifyKeyboard*). Kullaniciya onay penceresi
// ya da bildirim cikmaz; GNOME ust cubukta "ekran paylasiliyor" gostergesini gosterir (istenen davranis).
// Kareler `gst-launch-1.0 pipewiresrc` ile ham RGBA olarak bir borudan okunur (cgo yok); en son kare bellekte tutulur.
// Kullanilmayinca (mutterIdle) oturum kapatilir ve gosterge kalkar.

const (
	mutterRD       = "org.gnome.Mutter.RemoteDesktop"
	mutterSC       = "org.gnome.Mutter.ScreenCast"
	mutterDC       = "org.gnome.Mutter.DisplayConfig"
	mutterIdle     = 8 * time.Second
	mutterFirstFPS = 5 * time.Second // ilk kare icin en fazla bekleme
	mutterMaxFPS   = 30
)

type mutterMonitor struct {
	connector string
	rect      image.Rectangle // x,y: mantiksal konum; boyut: akisin piksel boyutu (fiziksel kip)
}

type mutterStream struct {
	path  dbus.ObjectPath
	node  uint32
	w, h  int
	cmd   *exec.Cmd
	mu    sync.Mutex
	frame []byte
	got   chan struct{} // ilk kare geldi
	once  sync.Once
	err   error
}

type mutterBackend struct {
	mu       sync.Mutex
	conn     *dbus.Conn
	session  dbus.BusObject // RemoteDesktop oturumu
	monitors []mutterMonitor
	monAt    time.Time
	streams  []*mutterStream // monitors ile ayni sira
	lastUse  time.Time
	idleStop chan struct{}

	availAt time.Time
	avail   bool
}

var mutter mutterBackend

// mutterAvailable: Wayland oturumu + Mutter ScreenCast/RemoteDesktop servisleri + gst pipewiresrc. Sonuc 30 sn onbellekte.
func mutterAvailable() bool {
	m := &mutter
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session != nil {
		return true
	}
	if !m.availAt.IsZero() && time.Since(m.availAt) < 30*time.Second {
		return m.avail
	}
	m.availAt = time.Now()
	m.avail = false
	if _, err := exec.LookPath("gst-launch-1.0"); err != nil {
		return false
	}
	if insp, err := exec.LookPath("gst-inspect-1.0"); err == nil {
		if exec.Command(insp, "pipewiresrc").Run() != nil {
			return false
		}
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	for _, name := range []string{mutterSC, mutterRD} {
		var owner string
		if conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, name).Store(&owner) != nil || owner == "" {
			return false
		}
	}
	m.avail = true
	return true
}

// mutterLocked: GNOME kilit ekrani acik mi. Mutter (46+) kilit ekranindayken uzak masaustu oturumu olusturmayi
// engeller ("Session creation inhibited") ve acik oturumlari kapatir; bu durumda yakalama mumkun degildir.
func mutterLocked() bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	var active bool
	if conn.Object("org.gnome.ScreenSaver", "/org/gnome/ScreenSaver").Call("org.gnome.ScreenSaver.GetActive", 0).Store(&active) != nil {
		return false
	}
	return active
}

// errMutterLocked, kilit ekrani yuzunden oturum acilamadi (kullaniciya yerellestirilmis metin gosterilir).
var errMutterLocked = errors.New(i18n.T("scr.err.wayland_locked"))

// mutterStartErr, oturum acma hatasini siniflar: kilit ekrani engeli ayri, anlasilir bir hatadir.
func mutterStartErr(step string, err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "inhibited") {
		return errMutterLocked
	}
	return fmt.Errorf("%s: %w", step, err)
}

// ---- monitorler (DisplayConfig.GetCurrentState) ----

func asSlice(v any) []any { s, _ := v.([]any); return s }

// parseMutterMonitors, GetCurrentState govdesinden monitor listesini cikarir (birincil once, sonra soldan saga).
// Boyut: monitorun gecerli kipinin piksel boyutu (donmus ekranda en/boy yer degistirir).
func parseMutterMonitors(body []any) []mutterMonitor {
	if len(body) < 3 {
		return nil
	}
	type mode struct{ w, h int }
	cur := map[string]mode{}
	for _, mv := range asSlice2(body[1]) {
		m := asSlice(mv)
		if len(m) < 2 {
			continue
		}
		spec := asSlice(m[0])
		if len(spec) == 0 {
			continue
		}
		conn, _ := spec[0].(string)
		for _, mdv := range asSlice2(m[1]) {
			md := asSlice(mdv)
			if len(md) < 7 {
				continue
			}
			props, _ := md[6].(map[string]dbus.Variant)
			if v, ok := props["is-current"]; ok {
				if b, _ := v.Value().(bool); b {
					w, _ := md[1].(int32)
					h, _ := md[2].(int32)
					cur[conn] = mode{int(w), int(h)}
				}
			}
		}
	}
	type lm struct {
		mon     mutterMonitor
		primary bool
	}
	var out []lm
	for _, lv := range asSlice2(body[2]) {
		l := asSlice(lv)
		if len(l) < 6 {
			continue
		}
		x, _ := l[0].(int32)
		y, _ := l[1].(int32)
		transform, _ := l[3].(uint32)
		primary, _ := l[4].(bool)
		mons := asSlice2(l[5])
		if len(mons) == 0 {
			continue
		}
		spec := asSlice(mons[0])
		if len(spec) == 0 {
			continue
		}
		conn, _ := spec[0].(string)
		md, ok := cur[conn]
		if !ok || md.w <= 0 || md.h <= 0 {
			continue
		}
		w, h := md.w, md.h
		if transform%2 == 1 { // 90 / 270 derece
			w, h = h, w
		}
		out = append(out, lm{mutterMonitor{connector: conn, rect: image.Rect(int(x), int(y), int(x)+w, int(y)+h)}, primary})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].primary != out[j].primary {
			return out[i].primary
		}
		if out[i].mon.rect.Min.X != out[j].mon.rect.Min.X {
			return out[i].mon.rect.Min.X < out[j].mon.rect.Min.X
		}
		return out[i].mon.rect.Min.Y < out[j].mon.rect.Min.Y
	})
	if len(out) == 0 {
		return nil
	}
	res := make([]mutterMonitor, len(out))
	for i, o := range out {
		res[i] = o.mon
	}
	return res
}

// asSlice2: godbus dizi-icinde-yapi degerlerini [][]any ya da []any olarak verebilir; ikisini de []any'ye indirger.
func asSlice2(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case [][]any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = t[i]
		}
		return out
	}
	return nil
}

func (m *mutterBackend) loadMonitorsLocked(conn *dbus.Conn) error {
	call := conn.Object(mutterDC, "/org/gnome/Mutter/DisplayConfig").Call(mutterDC+".GetCurrentState", 0)
	if call.Err != nil {
		return call.Err
	}
	mons := parseMutterMonitors(call.Body)
	if len(mons) == 0 {
		return errors.New("Mutter: monitor bulunamadi")
	}
	m.monitors, m.monAt = mons, time.Now()
	return nil
}

// monitorsCached: oturum acikken sabit; kapaliyken 5 sn'de bir yenilenir.
func (m *mutterBackend) monitorsCached() []mutterMonitor {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session == nil && (m.monitors == nil || time.Since(m.monAt) > 5*time.Second) {
		conn, err := dbus.ConnectSessionBus()
		if err == nil {
			_ = m.loadMonitorsLocked(conn)
			conn.Close()
		}
	}
	return m.monitors
}

func (m *mutterBackend) numDisplays() int { return len(m.monitorsCached()) }

func (m *mutterBackend) bounds(d int) image.Rectangle {
	mons := m.monitorsCached()
	if d < 0 || d >= len(mons) {
		return image.Rectangle{}
	}
	return mons[d].rect
}

// ---- oturum ----

func (m *mutterBackend) startLocked() error {
	if m.session != nil {
		return nil
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("oturum veri yolu: %w", err)
	}
	fail := func(e error) error { conn.Close(); return e }
	if err := m.loadMonitorsLocked(conn); err != nil {
		return fail(err)
	}
	var sessPath dbus.ObjectPath
	if err := conn.Object(mutterRD, "/org/gnome/Mutter/RemoteDesktop").Call(mutterRD+".CreateSession", 0).Store(&sessPath); err != nil {
		return fail(mutterStartErr("RemoteDesktop.CreateSession", err))
	}
	sess := conn.Object(mutterRD, sessPath)
	idv, err := sess.GetProperty(mutterRD + ".Session.SessionId")
	if err != nil {
		return fail(fmt.Errorf("SessionId: %w", err))
	}
	id, _ := idv.Value().(string)
	var scPath dbus.ObjectPath
	if err := conn.Object(mutterSC, "/org/gnome/Mutter/ScreenCast").Call(mutterSC+".CreateSession", 0,
		map[string]dbus.Variant{"remote-desktop-session-id": dbus.MakeVariant(id)}).Store(&scPath); err != nil {
		return fail(fmt.Errorf("ScreenCast.CreateSession: %w", err))
	}
	sc := conn.Object(mutterSC, scPath)
	// PipeWireStreamAdded sinyalleri Start'tan sonra gelir: once abone ol.
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(mutterSC+".Stream"), dbus.WithMatchMember("PipeWireStreamAdded")); err != nil {
		return fail(err)
	}
	sig := make(chan *dbus.Signal, 16)
	conn.Signal(sig)
	streams := make([]*mutterStream, len(m.monitors))
	byPath := map[dbus.ObjectPath]*mutterStream{}
	for i, mon := range m.monitors {
		var sp dbus.ObjectPath
		if err := sc.Call(mutterSC+".Session.RecordMonitor", 0, mon.connector,
			map[string]dbus.Variant{"cursor-mode": dbus.MakeVariant(uint32(1))}).Store(&sp); err != nil { // 1 = imlec goruntuye gomulu
			_ = sess.Call(mutterRD+".Session.Stop", 0).Err
			return fail(fmt.Errorf("RecordMonitor(%s): %w", mon.connector, err))
		}
		streams[i] = &mutterStream{path: sp, w: mon.rect.Dx(), h: mon.rect.Dy(), got: make(chan struct{})}
		byPath[sp] = streams[i]
	}
	if err := sess.Call(mutterRD+".Session.Start", 0).Err; err != nil {
		return fail(mutterStartErr("Session.Start", err))
	}
	deadline := time.After(5 * time.Second)
	for pending := len(streams); pending > 0; {
		select {
		case s := <-sig:
			if st := byPath[s.Path]; st != nil && st.node == 0 && len(s.Body) > 0 {
				if n, ok := s.Body[0].(uint32); ok {
					st.node = n
					pending--
				}
			}
		case <-deadline:
			_ = sess.Call(mutterRD+".Session.Stop", 0).Err
			return fail(errors.New("Mutter: PipeWire akisi zamaninda gelmedi"))
		}
	}
	conn.RemoveSignal(sig)
	m.conn, m.session, m.streams = conn, sess, streams
	m.lastUse = time.Now()
	m.idleStop = make(chan struct{})
	go m.idleLoop(m.idleStop)
	return nil
}

// idleLoop: mutterIdle suresince kare istenmezse oturumu kapatir (paylasim gostergesi kalkar).
func (m *mutterBackend) idleLoop(stop chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			m.mu.Lock()
			idle := m.session != nil && time.Since(m.lastUse) > mutterIdle
			m.mu.Unlock()
			if idle {
				m.stop()
				return
			}
		}
	}
}

func (m *mutterBackend) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.session == nil {
		return
	}
	close(m.idleStop)
	for _, st := range m.streams {
		st.kill()
	}
	_ = m.session.Call(mutterRD+".Session.Stop", 0).Err
	m.conn.Close()
	m.conn, m.session, m.streams = nil, nil, nil
}

func (s *mutterStream) kill() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
}

// startReader: gst-launch ile akisi ham RGBA karelere cevirip 3 numarali dosya tanimlayicisina yazdirir.
func (s *mutterStream) startReader() error {
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd := exec.Command("gst-launch-1.0", "-q",
		"pipewiresrc", "path="+strconv.FormatUint(uint64(s.node), 10), "do-timestamp=true", "!",
		// Kare hizi kaynakta sinirlanir (max-framerate); videorate degisken hizli PipeWire tamponlarinda cokuyor.
		"video/x-raw,max-framerate="+strconv.Itoa(mutterMaxFPS)+"/1", "!",
		"videoconvert", "!", "videoscale", "!",
		fmt.Sprintf("video/x-raw,format=RGBA,width=%d,height=%d", s.w, s.h), "!",
		"fdsink", "fd=3", "sync=false")
	cmd.ExtraFiles = []*os.File{pw}
	var stderr tailBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return fmt.Errorf("gst-launch-1.0: %w", err)
	}
	pw.Close()
	s.cmd = cmd
	go func() {
		defer pr.Close()
		buf := make([]byte, s.w*s.h*4)
		for {
			if _, err := io.ReadFull(pr, buf); err != nil {
				s.mu.Lock()
				s.err = errors.New("PipeWire akisi kesildi: " + stderr.String())
				s.mu.Unlock()
				s.once.Do(func() { close(s.got) })
				_ = cmd.Wait()
				return
			}
			s.mu.Lock()
			if s.frame == nil {
				s.frame = make([]byte, len(buf))
			}
			copy(s.frame, buf)
			s.mu.Unlock()
			s.once.Do(func() { close(s.got) })
		}
	}()
	return nil
}

func (m *mutterBackend) capture(d int) (*image.RGBA, error) {
	m.mu.Lock()
	if err := m.startLocked(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.lastUse = time.Now()
	if d < 0 || d >= len(m.streams) {
		m.mu.Unlock()
		return nil, errors.New("gecersiz monitor")
	}
	st := m.streams[d]
	if st.cmd == nil {
		if err := st.startReader(); err != nil {
			m.mu.Unlock()
			return nil, err
		}
	}
	m.mu.Unlock()
	select {
	case <-st.got:
	case <-time.After(mutterFirstFPS):
		return nil, errors.New("Mutter: ilk kare gelmedi")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.frame == nil {
		if st.err != nil {
			m.stopAsync() // akis koptu: sonraki cagri oturumu yeniden kurar
			return nil, st.err
		}
		return nil, errors.New("Mutter: kare yok")
	}
	if st.err != nil {
		m.stopAsync()
		return nil, st.err
	}
	img := image.NewRGBA(image.Rect(0, 0, st.w, st.h))
	copy(img.Pix, st.frame)
	return img, nil
}

func (m *mutterBackend) stopAsync() { go m.stop() }

// ---- girdi (ayni RemoteDesktop oturumu) ----

// streamFor: displayRect'in sol-ust kosesine gore monitor akisi (bulunamazsa ilk akis).
func (m *mutterBackend) streamForLocked(rect displayRect) *mutterStream {
	for i, mon := range m.monitors {
		if i < len(m.streams) && mon.rect.Min.X == rect.x && mon.rect.Min.Y == rect.y {
			return m.streams[i]
		}
	}
	if len(m.streams) > 0 {
		return m.streams[0]
	}
	return nil
}

// notify, oturum uzerinde bir Notify* cagrisi yapar; oturum yoksa (kimse izlemiyorken girdi) hata doner.
func (m *mutterBackend) notify(method string, args ...any) error {
	m.mu.Lock()
	sess := m.session
	m.mu.Unlock()
	if sess == nil {
		return errors.New("Mutter oturumu acik degil")
	}
	// Yanit beklenir (yerel veri yolu, ~0,2 ms): imza/oturum hatalari sessizce yutulmasin.
	return sess.Call(mutterRD+".Session."+method, 0, args...).Err
}

// Linux evdev dugme kodlari (input-event-codes.h).
const (
	evBtnLeft    = 0x110
	evBtnRight   = 0x111
	evBtnMiddle  = 0x112
	evBtnSide    = 0x113
	evBtnExtra   = 0x114
	mutterAxisV  = uint32(0) // dikey tekerlek
	mutterAxisH  = uint32(1) // yatay tekerlek
	xkShiftLSym  = uint32(0xffe1)
	mutterKeyGap = 4 * time.Millisecond
)

// mutterButton, tarayici dugme numarasini evdev koduna cevirir.
func mutterButton(b int) int32 {
	switch b {
	case 1:
		return evBtnMiddle
	case 2:
		return evBtnRight
	case 3:
		return evBtnSide
	case 4:
		return evBtnExtra
	}
	return evBtnLeft
}

// mutterKeysym, tus olayinin keysym'ini cozer: yazilabilir karakter (kisayol degilken) Key'den, digerleri fiziksel
// Code'dan (X11 yoluyla ayni oncelik). Duzen eslemesini ve gereken seviye degistiricilerini Mutter kendisi uygular.
func mutterKeysym(key, code string, shortcut bool) (uint32, bool) {
	if !shortcut {
		if r := singleRuneKey(key); r != 0 && r != ' ' {
			if sym := runeKeysym(r); sym != 0 {
				return sym, true
			}
		}
	}
	if sym, ok := codeToKeysym(code); ok {
		return sym, true
	}
	if sym, ok := keyNameKeysym(key); ok {
		return sym, true
	}
	if r := singleRuneKey(key); r != 0 {
		if sym := runeKeysym(r); sym != 0 {
			return sym, true
		}
	}
	return 0, false
}

// tailBuffer, yardimci surecin hata ciktisinin son 600 baytini tutar (tani icin).
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 600 {
		t.b = t.b[len(t.b)-600:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
