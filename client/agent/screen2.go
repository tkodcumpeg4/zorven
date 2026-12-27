package agent

import (
	"context"
	"errors"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Capturer, ekran yakalama soyutlamasi. Go surumu kbinani/screenshot kullanir;
// ileride ayri bir Rust yardimci sureci ayni arayuzu uygulayabilir.
//
// Sozlesme: Capture'in dondurdugu goruntu cagiranin malidir (yakalayici
// sonraki cagrilarda ayni tamponu yeniden KULLANMAMALI), Pix doldurulmus ve
// Stride >= 4*genislik olmalidir.
type Capturer interface {
	// NumDisplays, kullanilabilir monitor sayisi (0 => yakalama desteklenmiyor).
	NumDisplays() int
	// Bounds, monitorun sanal masaustundeki dikdortgeni.
	Bounds(display int) image.Rectangle
	// Capture, monitorun tam goruntusunu doner.
	Capture(display int) (*image.RGBA, error)
}

// TileEncoder, bir dikdortgen bolgeyi kodlar. enc protocol.Screen2Enc* degeridir.
// Donen yuk cagirana aittir (tamponu yeniden kullanilmaz).
type TileEncoder interface {
	Encode(img *image.RGBA, r image.Rectangle, quality int) (enc uint8, payload []byte, err error)
}

// goCapturer, platNumDisplays/platBounds/platCapture uzerinde Capturer
// (macOS disinda kbinani/screenshot, macOS'ta capture_darwin.go).
type goCapturer struct{}

func (goCapturer) NumDisplays() int { return platNumDisplays() }
func (goCapturer) Bounds(d int) image.Rectangle {
	return platBounds(d)
}
func (goCapturer) Capture(d int) (*image.RGBA, error) {
	return platCapture(d)
}

// Method, yakalama yontemi adi (platMethod: gdi|kbinani|darwin).
func (goCapturer) Method() string { return platMethod() }

// errScreen2Unsupported, yakalama yapilamayan platformlar icin acik hata.
var errScreen2Unsupported = errors.New("ekran yakalama bu platformda desteklenmiyor (macOS icin Ekran Kaydi izni ve macOS 14 veya oncesi gerekir)")

// screen2Params, oturumun degistirilebilir ayarlari.
type screen2Params struct {
	FPS, Quality, MaxWidth int
	Display                int // -1 => degistirme (yalniz guncellemede)
	// Layers dolu ise oturum katmanli calisir (screen2_layers pazarlandi).
	Layers []protocol.Screen2LayerSpec
	// HighFPS, sunucu screen2_fps60'i onayladiysa true: oturum 30 fps'in ustune
	// (screen2HighFPS) cikabilir. Yalniz oturum kurulurken okunur.
	HighFPS bool
}

// screen2Session, yakalama -> karo farki -> kodlama -> gonderme dongusu.
type screen2Session struct {
	id       string
	streamID uint64
	cap      Capturer
	enc      TileEncoder
	// send, tek ikili mesajı gonderir (kilit/zaman asimi cagirana aittir).
	send func(ctx context.Context, b []byte) error
	// onDisplay, izlenen monitor degisince (ve basta) girdi koordinatlari icin cagrilir.
	onDisplay func(display int, bounds image.Rectangle)
	// onSource, yakalanan goruntunun GERCEK piksel boyutu degisince (ve ilk karede) cagrilir; nil olabilir.
	// Sinirlardan (Bounds) degil yakalanan goruntuden gelir: DPI olceklemesinde ikisi farkli olabilir.
	onSource   func(display, w, h int)
	srcW, srcH int // son bildirilen boyut (yalniz captureLoop)
	srcDisplay int
	// onStats, saniyelik canli olcum ozetini yollar (FeatureScreen2Stats); nil => kapali.
	onStats func(protocol.Screen2Stats)
	met     *s2Metrics
	// lastSrc, yakalama dongusunun son tam goruntusu (ipucu: degisim yok turlari
	// ve anahtar kare istegi icin); yalniz captureLoop dokunur.
	lastSrc *image.RGBA
	// onAttach, yakalama oncesi (Windows girdi masaustune baglanma); nil olabilir.
	onAttach func()
	// onStatus, goruntu/girdi kisitlamasi degisince cagrilir (state: degraded,
	// detail: protocol.Degraded* ya da "" = kalkti); nil olabilir.
	onStatus func(state, detail string)
	// onLog, tanilama logu; nil olabilir.
	onLog func(msg string, args ...any)
	// wake, yakalama dongusunu bekleme suresinden erken uyandirir (girdi/anahtar kare).
	wake chan struct{}
	// vid, H.264 video modu (FeatureScreen2Video); nil => yalniz karo.
	vid *videoCtl

	display  int
	maxWidth int
	ctl      *adaptCtl
	// fpsCap, oturumun fps tavani (screen2MaxFPS ya da screen2_fps60 ile screen2HighFPS);
	// kurulumda atanir, sonra degismez. 0 => screen2MaxFPS.
	fpsCap int

	keyReq atomic.Bool

	// infoMu, istatistik dongusunun okudugu etkin katman listesi (captureLoop yazar).
	infoMu sync.Mutex
	info   []layerInfo

	// Katmanli mod (screen2_layers): bkz. screen2_layers.go.
	layered bool
	layerMu sync.Mutex
	layerIn layerUpdate // bekleyen guncelleme (en yenisi kazanir; anahtar istegi OR'lanir)
	// canvas, son kare tuvalinin boyutu (w<<32|h); imlec katmani okur.
	canvas atomic.Uint64
	setCh  chan screen2Params // kapasite 1; en son deger kazanir

	// Durulma yenilemesi (screen2_refine.go): katman -> hedef kalitenin altinda gitmis karolar.
	refMu  sync.Mutex
	refLow map[int]*lowMask

	seq uint32
	// istatistik (test/log)
	statMu sync.Mutex
	stats  screen2Stats
}

type screen2Stats struct {
	Frames, Keyframes int
	Bytes             int64
	// Refines, durulma yenilemesi olarak gonderilen kare sayisi.
	Refines int
}

func newScreen2Session(id string, streamID uint64, c Capturer, e TileEncoder,
	send func(context.Context, []byte) error, p screen2Params) *screen2Session {
	fpsCap := screen2MaxFPS
	if p.HighFPS {
		fpsCap = screen2HighFPS
	}
	switch {
	case p.FPS <= 0:
		p.FPS = 15
	case p.FPS > fpsCap:
		p.FPS = fpsCap // onaylanan tavanin ustu istenemez
	}
	if p.Quality <= 0 || p.Quality > 100 {
		p.Quality = 70
	}
	s := &screen2Session{
		id: id, streamID: streamID, cap: c, enc: e, send: send,
		display: p.Display, maxWidth: p.MaxWidth, fpsCap: fpsCap,
		ctl:   newAdaptCtl(p.Quality, p.FPS),
		setCh: make(chan screen2Params, 1),
		wake:  make(chan struct{}, 1),
		met:   newS2Metrics(time.Now()),
	}
	if len(p.Layers) > 0 {
		// Kalite tavani katman bazinda (spec.Quality); denetleyici yalniz dusurur.
		s.layered = true
		s.ctl = newAdaptCtl(100, p.FPS)
		s.layerIn = layerUpdate{set: true, layers: append([]protocol.Screen2LayerSpec(nil), p.Layers...)}
	}
	return s
}

// setLayerInfo, etkin katman kimlik/kalite ozetini (degistiyse) gunceller.
func (s *screen2Session) setLayerInfo(layers []*layerState) {
	s.infoMu.Lock()
	defer s.infoMu.Unlock()
	same := len(s.info) == len(layers)
	for i := 0; same && i < len(layers); i++ {
		same = s.info[i] == layerInfo{layers[i].spec.ID, layers[i].spec.Quality}
	}
	if same {
		return
	}
	s.info = s.info[:0:0]
	for _, st := range layers {
		s.info = append(s.info, layerInfo{st.spec.ID, st.spec.Quality})
	}
}

func (s *screen2Session) layerInfos() []layerInfo {
	s.infoMu.Lock()
	defer s.infoMu.Unlock()
	return append([]layerInfo(nil), s.info...)
}

// Feedback, sunucunun izleyici teslim ozetini uyarlama denetleyicisine isler
// (goroutine-guvenli). Mesajda bulunmayan ama kisiti olan katman "tikanmasiz" sayilir.
func (s *screen2Session) Feedback(m protocol.Screen2Feedback, now time.Time) {
	if !m.Valid() {
		return
	}
	seen := map[int]bool{}
	for _, l := range m.Layers {
		seen[l.ID] = true
		s.ctl.Feedback(l, m.WindowMs, now)
	}
	for _, id := range s.ctl.FeedbackIDs() {
		if !seen[id] {
			s.ctl.Feedback(protocol.Screen2FeedbackLayer{ID: id}, m.WindowMs, now)
		}
	}
	if s.vid != nil {
		s.vid.feedback(m, now)
	}
}

// canvasSize, son gonderilen karenin (tuval) boyutu; kare yoksa 0,0.
func (s *screen2Session) canvasSize() (w, h int) {
	v := s.canvas.Load()
	return int(v >> 32), int(v & 0xffffffff)
}

// Keyframe, bir sonraki turda tam kare gonderilmesini ister (goroutine-guvenli).
func (s *screen2Session) Keyframe() { s.keyReq.Store(true); s.Poke() }

// Poke, yakalama dongusunu hemen uyandirir (bosta yavaslamayi bitirir). Girdi
// geldiginde cagrilir: kullanici etkilesimi ekranin hemen guncellenmesini bekler.
func (s *screen2Session) Poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *screen2Session) status(state, detail string) {
	if s.onStatus != nil {
		s.onStatus(state, detail)
	}
}

func (s *screen2Session) logWarn(msg string, args ...any) {
	if s.onLog != nil {
		s.onLog(msg, args...)
	}
}

// Update, ayarlari canli degistirir (goroutine-guvenli, bloklamaz). Sifir
// alanlar degistirilmez; Display < 0 degistirilmez.
func (s *screen2Session) Update(p screen2Params) {
	for {
		select {
		case s.setCh <- p:
			return
		default:
		}
		select {
		case <-s.setCh: // eski bekleyeni at, yenisini koy
		default:
		}
	}
}

// maxFPS, oturumun fps tavani (kurulumda belirlenir; elle kurulmus oturumda 30).
func (s *screen2Session) maxFPS() int {
	if s.fpsCap <= 0 {
		return screen2MaxFPS
	}
	return s.fpsCap
}

func (s *screen2Session) applyParams(p screen2Params) (displayChanged bool) {
	mq, mf := s.ctl.MaxQ(), s.ctl.MaxFPS()
	if p.Quality > 0 && p.Quality <= 100 {
		mq = p.Quality
	}
	if p.FPS > 0 {
		mf = min(p.FPS, s.maxFPS())
	}
	s.ctl.SetMax(mq, mf)
	if p.MaxWidth > 0 {
		s.maxWidth = p.MaxWidth
	}
	if p.Display >= 0 && p.Display != s.display && p.Display < s.cap.NumDisplays() {
		s.display = p.Display
		return true
	}
	return false
}

func (s *screen2Session) notifyDisplay() {
	if s.onDisplay != nil {
		s.onDisplay(s.display, s.cap.Bounds(s.display))
	}
}

// --- screenManager baglantisi ----------------------------------------------

// runScreen2, screen2 oturumunu surdurur ve bitince oturumu kapatir.
func (sm *screenManager) runScreen2(ctx context.Context, ss *screenSession, p screen2Params) {
	defer sm.finish(ss)
	s := newScreen2Session(ss.id, ss.streamID, newPlatCapturer(), newGoTileEncoder(), sm.cs.sendScreenFrame, p)
	if sm.cs.screen2Stats {
		s.onStats = func(st protocol.Screen2Stats) {
			st.SessionID = ss.id
			_ = sm.cs.sendControl(ctx, st, protocol.TypeScreen2Stats)
		}
	}
	if sm.cs.screen2Video {
		s.vid = newVideoCtl(s)
	}
	s.onAttach = func() { attachToInputDesktop() }
	s.onLog = func(msg string, args ...any) { sm.cs.log.Warn(msg, append([]any{"session", ss.id}, args...)...) }
	if sm.cs.screenInputStatus {
		s.onStatus = func(state, detail string) {
			sm.sendInputStatus(ctx, ss.id, inputResult{State: state, Detail: detail})
		}
	}
	s.onDisplay = func(d int, b image.Rectangle) {
		ss.setBounds(displayRect{x: b.Min.X, y: b.Min.Y, w: b.Dx(), h: b.Dy()})
		// Baslangicta ve secili monitor degisince: monitor sayisi + secili indeks (boyut ilk yakalamada gelir).
		sm.sendScreenInfo(ctx, ss.id, d, s.cap.NumDisplays(), 0, 0)
	}
	// Yakalanan goruntunun gercek piksel boyutu (ilk karede ve cozunurluk/monitor degisince).
	s.onSource = func(d, w, h int) { sm.sendScreenInfo(ctx, ss.id, d, s.cap.NumDisplays(), w, h) }
	ss.boundsMu.Lock()
	ss.s2 = s
	ss.boundsMu.Unlock()
	sm.startAux(ctx, ss, s)
	// Yakalama is parcacigina bagli olmali (Windows masaustu baglama).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	attachToInputDesktop()
	if err := s.run(ctx); err != nil {
		sm.sendError(ctx, ss.id, err.Error())
	}
}

// screen2Keyframe, panelin anahtar kare istegini oturuma iletir.
func (sm *screenManager) screen2Keyframe(id string) {
	sm.mu.Lock()
	ss := sm.sessions[id]
	sm.mu.Unlock()
	if ss != nil {
		if s := ss.getS2(); s != nil {
			s.Keyframe()
		}
	}
}

// screen2Layers, sunucunun etkin katman kumesi guncellemesini oturuma iletir.
func (sm *screenManager) screen2Layers(m protocol.Screen2Layers) {
	sm.mu.Lock()
	ss := sm.sessions[m.SessionID]
	sm.mu.Unlock()
	if ss != nil {
		if s := ss.getS2(); s != nil {
			s.SetLayers(m.Layers, m.Key)
		}
	}
}

// screen2Feedback, sunucunun geri bildirimini oturuma iletir.
func (sm *screenManager) screen2Feedback(m protocol.Screen2Feedback) {
	sm.mu.Lock()
	ss := sm.sessions[m.SessionID]
	sm.mu.Unlock()
	if ss != nil {
		if s := ss.getS2(); s != nil {
			s.Feedback(m, time.Now())
		}
	}
}

// screen2Settings, canli ayar guncellemesini oturuma iletir.
func (sm *screenManager) screen2Settings(m protocol.Screen2Settings) {
	sm.mu.Lock()
	ss := sm.sessions[m.SessionID]
	sm.mu.Unlock()
	if ss != nil {
		if s := ss.getS2(); s != nil {
			s.Update(screen2Params{FPS: m.FPS, Quality: m.Quality, MaxWidth: m.MaxWidth, Display: m.Display})
		}
	}
}
