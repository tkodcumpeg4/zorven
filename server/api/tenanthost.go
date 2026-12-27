package api

// Kiraci icerik alan adi (ZORVEN_TUNNEL_DOMAIN): yonetici ad raporu
// (docs/tunel-alan-adi-gecisi.md). Esleme kurali tenanthost paketindedir.

import (
	"net/http"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
)

func (s *Server) registerTenantHostRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/tunnel-domain/report", s.adminTunnelDomainReport)
}

// adminTunnelDomainReport, GET /api/v1/admin/tunnel-domain/report?domain=<icerik alani>: ZORVEN_TUNNEL_DOMAIN
// acilmadan once rezerve etiketli adlari listeler.
// domain verilmezse yapilandirilmis icerik alani; o da yoksa 422.
func (s *Server) adminTunnelDomainReport(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden", "bu uc yalnizca platform yoneticisi icindir")
		return
	}
	dom := strings.TrimSpace(r.URL.Query().Get("domain"))
	if dom == "" {
		dom = s.TenantHosts.Content()
	}
	if dom == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "missing_domain", "domain sorgu parametresi (ornek zorven.dev) gerekli")
		return
	}
	m, err := tenanthost.New(s.PlatformDomain, dom)
	if err != nil || m == nil {
		msg := "gecersiz icerik alani"
		if err != nil {
			msg = err.Error()
		}
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_domain", msg)
		return
	}
	if s.TenantHosts.Enabled() {
		m.Reserved = s.TenantHosts.Reserved
	}
	hosts, err := s.Store.AdminListAllHostnames(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	names := make([]tenanthost.Entry, 0, len(hosts))
	for _, h := range hosts {
		if h.Type == store.HostTypeCustom {
			continue
		}
		names = append(names, tenanthost.Entry{FQDN: h.FQDN, Type: h.Type, Tenant: h.TenantSlug})
	}
	writeJSON(w, http.StatusOK, m.BuildReport(names))
}
