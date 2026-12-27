package ingress

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/accesslog"
	"github.com/tkodcumpeg4/zorven/server/door"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/visitorauth"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Web ile kapi acma (web door) ziyaretci arayuzu.
//
// Kapi hostname'i (door--<ad>--<kiraci>.<platform>) router'da HostRoute.Door != nil
// ile isaretlidir. Bu host'a gelen istekler tunele proxylenmez:
//
//	/_zva/*       OAuth giris uclari (mevcut visitorauth)
//	/_zvb/*       Basic giris formu uclari (mevcut)
//	/_zvd/close   POST: ziyaretcinin kendi IP'si icin kapiyi kapat
//	/             GET: giris sayfasi; giris varsa YALNIZ onay sayfasi (grant ACMAZ)
//	/             POST: Origin/Referer + imzali CSRF jetonu dogrulanirsa grant acar
//	              ve "kapi acildi" sayfasini gosterir
//
// Giris dogrulamasi tunelin MEVCUT erisim politikasini (basic/oauth) kullanir.

const doorClosePath = "/_zvd/close"

// serveDoor, kapi hostname'ine gelen istegi ele alir.
func (h *Handler) serveDoor(w http.ResponseWriter, r *http.Request, tun store.HostRoute) {
	if h.Door == nil {
		writeError(w, r, http.StatusNotFound, protocol.CodeTunnelNotFound, "Bulunamadi.")
		return
	}
	lang := pickLang(r)
	t := pageTexts[lang]

	// Plan kapisi: kiracinin plani web kapiyi icermiyorsa (kapi plan nedeniyle
	// kapatilmis ya da hic acilamaz) giris sunulmaz, bilgi sayfasi gosterilir.
	if !h.Door.PlanAllowed(tun.TenantID) {
		h.renderDoorUnavailable(w, r, t.doorUnavailTitle, t.doorUnavailMsg, lang)
		return
	}
	// Kapi kapali (ornegin plan nedeniyle kalici kapatilmisti, plan simdi yeterli):
	// kapi yok, eski davranis.
	if tun.Door != nil && tun.Door.Disabled {
		writeError(w, r, http.StatusNotFound, protocol.CodeTunnelNotFound, "Bulunamadi.")
		return
	}

	// Giris uclari erisim denetiminden muaftir (kimlik dogrulamanin kendisi).
	if h.Visitor != nil && h.Visitor.Enabled() && visitorauth.HandlesPath(r.URL.Path) {
		h.Visitor.ServeTunnelEndpoint(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/_zvb/") {
		h.serveBasicEndpoint(w, r, tun)
		return
	}

	// Giris yontemi yapilandirilmamissa (none/kapali) kapi acilamaz: fail-closed.
	if !tun.AccessEnabled || (tun.AccessMode != "basic" && tun.AccessMode != "oauth") {
		h.renderDoorUnavailable(w, r, t.unconfTitle, t.unconfMsg, lang)
		return
	}

	isClose := r.URL.Path == doorClosePath
	if !isClose && r.URL.Path != "/" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if isClose && r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !isClose && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, protocol.CodeAccessDenied, "Yontem desteklenmiyor.")
		return
	}
	// Durum degistiren istekler (kapi ac/kapat): baska siteden tetiklenemesin.
	// Origin (yoksa Referer) bu kapi hostuyla ayni olmali; ikisi de yoksa reddedilir.
	isOpen := !isClose && r.Method == http.MethodPost
	if isClose || isOpen {
		if !sameOriginRequest(r) {
			writeError(w, r, http.StatusForbidden, protocol.CodeAccessDenied, "Gecersiz istek kaynagi.")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		_ = r.ParseForm()
	}

	// Oturum iptali: grant iptal edilen (ya da kapiyi kapatan) kisinin ESKI oturum
	// cerezi kapiyi yeniden acamaz; cerezler silinir, giris sayfasi gosterilir.
	if h.doorSessionRevoked(r, tun) {
		clearDoorCookies(w)
		r = withoutSessionCookies(r)
	}

	// Giris denetimi: login sayfasi / yonlendirme enforceAccess tarafindan yazilir.
	if !h.enforceAccess(w, r, tun) {
		return
	}

	identity, method := h.doorIdentity(r, tun)
	ip := clientIP(r)
	target := door.Target{
		TenantID: tun.TenantID, TunnelID: tun.TunnelID,
		Host: normalizeHost(r.Host), DurationSec: tun.Door.DurationSec,
	}

	if isClose {
		if _, err := h.Door.Close(r.Context(), target, ip, identity, method, r.UserAgent()); err != nil {
			h.Log.Warn("door: kapi kapatilamadi", "tunnel", tun.TunnelID, "hata", err)
			writeError(w, r, http.StatusInternalServerError, protocol.CodeAccessDenied, "Kapi kapatilamadi.")
			return
		}
		// Oturum cerezlerini sil: tekrar girmek icin yeniden giris gerekir.
		clearDoorCookies(w)
		renderAccessPage(w, r, http.StatusOK, accessPageData{
			Lang: lang, Code: "door_closed", Kind: pageDoorClosed,
			Heading: t.doorClosedTitle, Message: t.doorClosedMsg,
			CloseHref: "/", ReopenText: t.doorReopen,
		})
		return
	}

	// GET/HEAD kapi ACMAZ (yan etkisiz): linkler (e-posta vb.) ve guvenlik taramalari
	// bu sayfaya duser; grant yalniz imzali jetonlu POST ile acilir (CSRF).
	if r.Method != http.MethodPost {
		if r.Method == http.MethodHead {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			return
		}
		renderAccessPage(w, r, http.StatusOK, accessPageData{
			Lang: lang, Code: "door_confirm", Kind: pageDoorConfirm,
			Heading: t.doorConfirmTitle, Message: t.doorConfirmMsg,
			OpenText: t.doorConfirmBtn,
			CSRF:     h.Door.IssueCSRFToken(tun.TunnelID, normalizeHost(r.Host), ip),
		})
		return
	}
	if !h.Door.VerifyCSRFToken(r.PostFormValue("zv_csrf"), tun.TunnelID, normalizeHost(r.Host), ip) {
		writeError(w, r, http.StatusForbidden, protocol.CodeAccessDenied, "Gecersiz ya da suresi dolmus istek jetonu. Sayfayi yenileyin.")
		return
	}

	g, _, err := h.Door.Open(r.Context(), target, ip, identity, method, r.UserAgent())
	if err != nil {
		if errors.Is(err, door.ErrNotAvailable) {
			h.renderDoorUnavailable(w, r, t.doorUnavailTitle, t.doorUnavailMsg, lang)
			return
		}
		h.Log.Warn("door: kapi acilamadi", "tunnel", tun.TunnelID, "hata", err)
		writeError(w, r, http.StatusInternalServerError, protocol.CodeAccessDenied, "Kapi acilamadi.")
		return
	}
	pd := accessPageData{
		Lang: lang, Code: "door_open", Kind: pageDoorOpen,
		Heading: t.doorOpenTitle, Message: t.doorOpenMsg,
		Rows:      h.doorRows(tun, g, t, time.Now()),
		CloseText: t.doorClose,
	}
	h.attachAddrProbe(&pd, g, normalizeHost(r.Host))
	renderAccessPage(w, r, http.StatusOK, pd)
}

// sameOriginRequest: Origin varsa (ve "null" degilse) host'u istek hostuyla ayni olmali;
// Origin yoksa Referer'in host'u ayni olmali. Ikisi de yoksa ya da "null" ise false.
func sameOriginRequest(r *http.Request) bool {
	check := func(raw string) bool {
		u, err := url.Parse(raw)
		return err == nil && u.Host != "" && strings.EqualFold(normalizeHost(u.Host), normalizeHost(r.Host))
	}
	if o := r.Header.Get("Origin"); o != "" {
		return o != "null" && check(o)
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		return check(ref)
	}
	return false
}

// attachAddrProbe, kapi sayfasina diger IP ailesini ogrenen yan kanal fetch'ini ekler.
// Yan kanal kapaliysa, diger aile hosta tanimli degilse ya da o aile zaten grant'e
// bagliysa hicbir sey eklemez. Basarisizlik ana grant'i etkilemez (sessizce atlanir).
func (h *Handler) attachAddrProbe(pd *accessPageData, g store.DoorGrant, doorHost string) {
	if h.Door == nil || len(g.ExtraIPs) > 0 {
		return
	}
	host := h.Door.AddrHost(g.IP)
	if host == "" {
		return
	}
	tok := h.Door.IssueAddrToken(g, doorHost)
	if tok == "" {
		return
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return
	}
	pd.ScriptNonce = base64.RawURLEncoding.EncodeToString(nonce)
	pd.ConnectHost = host
	pd.AddrURL = "https://" + host + door.AddrPath + "?t=" + url.QueryEscape(tok)
}

func (h *Handler) renderDoorUnavailable(w http.ResponseWriter, r *http.Request, title, msg, lang string) {
	renderAccessPage(w, r, http.StatusForbidden, accessPageData{
		Lang: lang, Code: protocol.CodeAccessDenied, Kind: pageUnconfigured,
		Heading: title, Message: msg,
	})
}

// doorIdentity, dogrulanmis istegin kimligini (kullanici adi / e-posta) ve yontemini doner.
func (h *Handler) doorIdentity(r *http.Request, tun store.HostRoute) (identity, method string) {
	switch tun.AccessMode {
	case "oauth":
		if h.Visitor != nil {
			if email, _, ok := h.Visitor.SessionInfoWith(r, visitorauth.PolicyFromConfig(tun.AccessConfig)); ok {
				return truncateIdentity(email), accesslog.MethodOAuth
			}
		}
		return "", accesslog.MethodOAuth
	default:
		if user, _, ok := r.BasicAuth(); ok {
			return truncateIdentity(user), accesslog.MethodBasic
		}
		return truncateIdentity(parseBasicConfig(tun.AccessConfig).Username), accesslog.MethodBasic
	}
}

// doorSessionRevoked, istekteki Basic/OAuth oturum cerezi bu tunel icin iptal edilmis
// (verilisi son iptalden once/esit) mi. Cerez yoksa/gecersizse false (zaten giris istenir).
func (h *Handler) doorSessionRevoked(r *http.Request, tun store.HostRoute) bool {
	switch tun.AccessMode {
	case "oauth":
		if h.Visitor == nil {
			return false
		}
		email, issued, ok := h.Visitor.SessionInfoWith(r, visitorauth.PolicyFromConfig(tun.AccessConfig))
		if !ok {
			return false
		}
		return h.sessionRevoked(tun.TunnelID, email, issued)
	case "basic":
		cfg := parseBasicConfig(tun.AccessConfig)
		issued, ok := h.basicCookieIssued(r, tun, cfg)
		if !ok {
			return false
		}
		return h.sessionRevoked(tun.TunnelID, truncateIdentity(cfg.Username), issued)
	}
	return false
}

// withoutSessionCookies, istegin kopyasindan Zorven oturum cerezlerini cikarir.
func withoutSessionCookies(r *http.Request) *http.Request {
	r2 := r.Clone(r.Context())
	vals := stripAuthCookies(r.Header.Values("Cookie"))
	r2.Header.Del("Cookie")
	for _, v := range vals {
		r2.Header.Add("Cookie", v)
	}
	return r2
}

// clearDoorCookies, Basic ve OAuth ziyaretci oturum cerezlerini siler.
func clearDoorCookies(w http.ResponseWriter) {
	for _, name := range []string{basicCookie, "_zva_session"} {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(0, 0),
			HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
		})
	}
}

// doorConnectAddr, ziyaretciye gosterilen baglanti adresi (host:port).
func (h *Handler) doorConnectAddr(tun store.HostRoute) string {
	d := tun.Door
	if d == nil {
		return ""
	}
	if d.Exposure == store.ExposureSNI {
		if d.TunnelHost == "" {
			return ""
		}
		return h.hostsPrimary(d.TunnelHost) + ":443"
	}
	host := h.PlatformDomain
	if h.PortHost != nil {
		if ph := h.PortHost(d.PublicIP); ph != "" {
			host = ph
		}
	}
	if host == "" {
		host = h.hostsPrimary(d.TunnelHost)
	}
	if host == "" || d.PublicPort == 0 {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(d.PublicPort))
}

func (h *Handler) doorRows(tun store.HostRoute, g store.DoorGrant, t pageText, now time.Time) []doorRow {
	// Ana adres + (varsa) ek adres aile etiketiyle; diger aile yan kanaldan sonra dolar.
	rows := []doorRow{{Label: familyLabel(t, g.IP), Value: g.IP}}
	for _, x := range g.ExtraIPs {
		rows = append(rows, doorRow{Label: familyLabel(t, x), Value: x})
	}
	if h.Door != nil && len(g.ExtraIPs) == 0 && h.Door.AddrHost(g.IP) != "" {
		other := t.doorIPv6
		if strings.Contains(g.IP, ":") {
			other = t.doorIPv4
		}
		rows = append(rows, doorRow{ID: "zv-other", Label: other, Hidden: true})
	}
	if g.Identity != "" {
		rows = append(rows, doorRow{Label: t.doorIdentity, Value: g.Identity})
	}
	rows = append(rows, doorRow{
		Label: t.doorUntil,
		Value: g.ExpiresAt.UTC().Format("2006-01-02 15:04") + " UTC (" + remainingText(t, g.ExpiresAt.Sub(now)) + ")",
	})
	if addr := h.doorConnectAddr(tun); addr != "" {
		rows = append(rows, doorRow{Label: t.doorAddr, Value: addr})
	}
	if tun.Door != nil {
		proto := strings.ToUpper(tun.Door.Proto)
		if tun.Door.Exposure == store.ExposureSNI {
			proto += " / SNI"
		}
		rows = append(rows, doorRow{Label: t.doorProto, Value: proto})
	}
	return rows
}

// familyLabel, adresin ailesine gore "IPv4 (izinli)" / "IPv6 (izinli)" etiketi.
func familyLabel(t pageText, ip string) string {
	if strings.Contains(ip, ":") {
		return t.doorIPv6
	}
	return t.doorIPv4
}

// remainingText, kalan sureyi "11 sa 59 dk kaldi" bicimine cevirir.
func remainingText(t pageText, d time.Duration) string {
	if d < 0 {
		d = 0
	}
	mins := int(d.Minutes())
	if mins >= 24*60 {
		return fmt.Sprintf(t.doorRemainingDaysFmt, mins/(24*60), (mins%(24*60))/60)
	}
	return fmt.Sprintf(t.doorRemainingFmt, mins/60, mins%60)
}
