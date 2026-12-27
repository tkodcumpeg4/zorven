package ingress

import (
	"net/http"

	"github.com/tkodcumpeg4/zorven/server/tenanthost"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// serveLegacyHost, platform alanindaki emekliye ayrilmis kiraci adina gelen istegi yanitlar: icerik ASLA
// sunulmaz. redirect: ayni yol ve sorguyla icerik alanindaki ada 308 (yontem ve govde korunur; tarayici
// onbellege alabilir). off: 404, yeni adres iletide yazar. Yanit noindex tasir ki eski ad dizinden dussun.
func (h *Handler) serveLegacyHost(w http.ResponseWriter, r *http.Request, act tenanthost.LegacyMode, primary string) {
	w.Header().Set("X-Robots-Tag", "noindex")
	if act == tenanthost.LegacyRedirect && primary != "" {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.Redirect(w, r, "https://"+primary+r.URL.RequestURI(), http.StatusPermanentRedirect)
		return
	}
	msg := "Bu adres artik kullanilmiyor."
	if primary != "" {
		msg += " Yeni adres: https://" + primary
	}
	writeError(w, r, http.StatusNotFound, protocol.CodeTunnelNotFound, msg)
}
