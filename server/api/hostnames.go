package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/domain"
	"github.com/tkodcumpeg4/zorven/server/store"
)

// labelRe, tek bir DNS etiketi: harf/rakamla baslar ve biter, arada tire olur.
// RFC 1123 geregi en fazla 63 karakter.
var labelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// validateLabel, kullanicinin sectigi kisa adi dogrular.
//
// "--" YASAK: kiraci ayraci odur (<tunel>--<kiraci>). Serbest birakilirsa bir
// kullanici "api--baskakiraci" alip baska kiracinin kapsamli adini TAKLIT
// edebilirdi.
func validateLabel(label string) error {
	if !labelRe.MatchString(label) {
		return errors.New("ad yalnizca kucuk harf, rakam ve tire icerebilir; " +
			"harf veya rakamla baslayip bitmeli (en fazla 63 karakter)")
	}
	if strings.Contains(label, "--") {
		return errors.New("ad ardisik tire (--) iceremez; " +
			"bu ayrac kiraci adlari icin ayrilmistir")
	}
	return nil
}

// scopedFQDN, kiraci kapsamli adi uretir: <tunel>--<kiraci>.<platform>
//
// TEK ETIKET olmasi kritik: "api.acme.rpshell.app" gibi noktali bir bicim
// kiraci basina AYRI wildcard sertifika gerektirir ve Let's Encrypt'in
// kayitli-domain basina haftalik sinirina takilir. "--" ayraciyla tek bir
// *.<platform> sertifikasi hepsini kapsar.
func scopedFQDN(tunnelName, tenantSlug, platform string) string {
	return tunnelName + "--" + tenantSlug + "." + platform
}

// brandReservedMsg, marka deseniyle (zorven/rpshell iceren) reddedilen adlar icin.
const brandReservedMsg = "bu ad marka korumasi nedeniyle ayrilmis (zorven / rpshell iceren adlar alinamaz)"

// --- hostnames -------------------------------------------------------------

// decorateHostname, depodaki adin API gosterimine birincil/ikincil adresini ekler (ZORVEN_TUNNEL_DOMAIN;
// kapaliyken hicbir sey yapmaz). Platform alani altinda olmayan (ozel alan adi) adlar degismez.
func (s *Server) decorateHostname(h *store.Hostname) {
	if !s.TenantHosts.Enabled() || h.FQDN == "" {
		return
	}
	if p, also := s.TenantHosts.Display(h.FQDN); p != h.FQDN {
		h.PrimaryFQDN, h.AlsoFQDN = p, also
	}
}

// decorateHostnames, bir listedeki tum adlari yerinde donusturur.
func (s *Server) decorateHostnames(list []store.Hostname) {
	for i := range list {
		s.decorateHostname(&list[i])
	}
}

// publicFQDN, depodaki adin kullaniciya gosterilecek birincil adresi (kapaliyken adin kendisi).
func (s *Server) publicFQDN(fqdn string) string { return s.TenantHosts.PrimaryOnly(fqdn) }

func (s *Server) listHostnames(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeHostnamesRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	projID, _ := s.projectFor(r)
	if legacyCursorMode(r) {
		var list []store.Hostname
		var err error
		if projID != "" {
			list, err = s.Store.ListHostnamesByProject(r.Context(), tenantID, projID)
		} else {
			list, err = s.Store.ListHostnames(r.Context(), tenantID)
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		if list == nil {
			list = []store.Hostname{}
		}
		limit, cursor, _ := parsePage(r)
		page, next, more := paginate(list, func(h store.Hostname) string { return h.ID }, limit, cursor)
		s.decorateHostnames(page)
		setPageHeaders(w, r, next, more)
		writeJSON(w, http.StatusOK, page)
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	list, total, err := s.Store.ListHostnamesPage(r.Context(), tenantID, projID, pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []store.Hostname{}
	}
	setPageTotals(w, pg, len(list), total)
	s.decorateHostnames(list)
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createHostname(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeHostnamesWrite) {
		return
	}
	var body struct {
		TunnelID string `json:"tunnel_id"`
		Name     string `json:"name"`
		// Kind: "scoped" (varsayilan) -> <ad>--<kiraci>.<platform>;
		// "short" -> <ad>.<platform> (global, ilk gelen alir; Pro ve ustu).
		Kind string `json:"kind"`
	}
	if !decode(w, r, &body) {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	switch kind {
	case "", "scoped":
		kind = "scoped"
	case "short":
	default:
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_kind",
			`kind "scoped" veya "short" olmali`)
		return
	}
	if body.Name == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "missing_fields",
			"name zorunlu")
		return
	}
	// Platform domaini yoksa ad uretemeyiz: tek etiket kendi basina bir adres
	// degildir. Sessizce yanlis bir ad kaydetmektense acikca soyluyoruz.
	if s.PlatformDomain == "" {
		writeJSONError(w, http.StatusServiceUnavailable, "no_platform_domain",
			"sunucuda subdomain tahsisi kapali (--platform-domain verilmemis)")
		return
	}

	name := strings.ToLower(strings.TrimSpace(body.Name))
	if err := validateLabel(name); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_name", err.Error())
		return
	}

	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}

	var fqdn string
	htype := store.HostTypeScoped
	if kind == "short" {
		// Kisa ad (global, ilk gelen alir): acik surumde sayi siniri yoktur;
		// platform yoneticisi marka/rezerve desen kurallarindan muaftir.
		platAdmin := isPlatformAdmin(r.Context())
		if !platAdmin && store.ContainsBrandKeyword(name) {
			writeJSONError(w, http.StatusConflict, "name_reserved", brandReservedMsg)
			return
		}
		// Tam eslesmeli rezerve adlar (altyapi hostlari dahil) platform
		// yoneticisi icin de gecerlidir; yalnizca marka DESENI ve kota muaftir.
		reserved, err := s.Store.IsReservedName(r.Context(), name)
		if err != nil {
			s.fail(w, err)
			return
		}
		fqdn = name + "." + s.PlatformDomain
		// K1: reserved_names tablosu eksik kalsa bile platformun calisma zamanindaki
		// kendi hostlari (--control-host, analytics, ziyaretci callback'i) alinamaz.
		if !reserved && s.ReservedHost != nil && s.ReservedHost(fqdn) {
			reserved = true
		}
		if reserved {
			writeJSONError(w, http.StatusConflict, "name_reserved",
				"bu ad platform icin ayrilmis")
			return
		}
		htype = store.HostTypeGlobal
	} else {
		// Kiraci kapsamli ad: "--" ayraci yuzunden global adlarla cakisamaz
		// (validateLabel "--" iceren girdiyi zaten reddetti). Marka deseni
		// (zorven/rpshell iceren etiket) kimlik avini onlemek icin burada da
		// reddedilir; platform yoneticisi bile muaf degildir.
		if store.ContainsBrandKeyword(name) {
			writeJSONError(w, http.StatusConflict, "name_reserved", brandReservedMsg)
			return
		}
		tenant, err := s.Store.GetTenant(r.Context(), tenantID)
		if err != nil {
			s.fail(w, err)
			return
		}
		fqdn = scopedFQDN(name, tenant.Slug, s.PlatformDomain)
	}

	// Tunel belirtilmisse bu kiraciya ait mi?
	if body.TunnelID != "" {
		if _, err := s.Store.GetTunnel(r.Context(), tenantID, body.TunnelID); err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, "tunnel_not_found",
				"belirtilen tunnel_id bulunamadi")
			return
		}
	}

	projID, _ := s.projectFor(r)
	h, err := s.Store.AddHostnameWithProject(r.Context(), tenantID, body.TunnelID, fqdn, htype, projID)
	if errors.Is(err, store.ErrHostnameTaken) {
		writeJSONError(w, http.StatusConflict, "hostname_taken", fqdn+" zaten alinmis")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}

	s.tunnelsChanged()
	s.autoScanHostname(r.Context(), fqdn)
	s.decorateHostname(&h)
	writeJSON(w, http.StatusCreated, h)
}

type customHostnameRequest struct {
	TunnelID string `json:"tunnel_id"`
	FQDN     string `json:"fqdn"`
}

type customHostnameResponse struct {
	store.Hostname
	Instructions domain.VerificationInstructions `json:"instructions"`
	// AutoVerified, yeni FQDN'in ust zone'u ( or. example.net) bu kiracida zaten
	// dogrulanmis oldugu icin DNS dogrulamasi olmadan hemen verified edildiyse true.
	AutoVerified bool `json:"auto_verified,omitempty"`
	// ParentZone, AutoVerified true ise dogrulamayi devreden ust zone FQDN'i.
	ParentZone string `json:"parent_zone,omitempty"`
	// DNSPointed, AutoVerified iken adin zaten platforma yonlendirilip
	// yonlendirilmedigi. Sahiplik dogrulanmis olsa da CNAME kaydi yoksa trafik
	// gelmez; panel bu durumda yalnizca CNAME adimini gosterir.
	DNSPointed *bool `json:"dns_pointed,omitempty"`
}

// pushTunnelClient, bir hostname degisikliginden etkilenen tunelin istemcisine
// (ve replikalarina) guncel tunel+ad listesini iter. Tunel yoksa sessiz gecer.
func (s *Server) pushTunnelClient(ctx context.Context, tenantID, tunnelID string) {
	if tunnelID == "" {
		return
	}
	t, err := s.Store.GetTunnel(ctx, tenantID, tunnelID)
	if err != nil {
		return
	}
	s.pushClientConfig(t.ClientID)
	if reps, err := s.Store.ListTunnelReplicas(ctx, tenantID, tunnelID); err == nil {
		for _, c := range reps {
			s.pushClientConfig(c)
		}
	}
}

// dnsCheckHostname, POST /api/v1/hostnames/{id}/dns-check — adin platforma
// yonlendirilip yonlendirilmedigini canli DNS ile denetler.
func (s *Server) dnsCheckHostname(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeHostnamesRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant", "istek kiraci kapsami olmadan ulasti")
		return
	}
	h, err := s.Store.GetHostnameByID(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	inst := s.instructionsFor(ctx, h)
	writeJSON(w, http.StatusOK, map[string]any{
		"fqdn":         h.FQDN,
		"pointed":      domain.PointsToPlatform(ctx, nil, h.FQDN, s.PlatformDomain),
		"cname_target": inst.CNAMETarget,
		"apex":         inst.Apex,
		"a_records":    inst.ARecords,
		"record_name":  inst.RecordName,
		// wildcard: kayit edilebilir alanda platforma isaret eden *.alan kaydi var mi.
		"wildcard": domain.HasWildcard(ctx, nil, h.FQDN, s.PlatformDomain),
		"zone":     domain.Zone(h.FQDN),
	})
}

// instructionsFor, DNS talimatlarini uretir. A kaydi icin platform IPv4
// adresleri HER ZAMAN eklenir: kok adda zorunlu (CNAME kullanilamaz), alt
// alanda CNAME'e alternatif (ve kokte joker * kaydi icin).
func (s *Server) instructionsFor(ctx context.Context, h store.Hostname) domain.VerificationInstructions {
	inst := domain.GetInstructions(h.FQDN, h.VerifyToken, s.PlatformDomain)
	inst.ARecords = domain.PlatformIPv4s(ctx, nil, s.PlatformDomain)
	return inst
}

// verifiedParentZone, fqdn'in ust zone'u (or. api.example.net icin example.net) kiracida
// zaten dogrulanmis bir custom hostname mi diye bakar. Birden fazla ata varsa EN
// UZUN (en yakin) eslesmeyi doner. Eslesme yoksa "" doner.
func verifiedParentZone(hosts []store.Hostname, fqdn string) string {
	fqdn = strings.ToLower(strings.TrimSuffix(fqdn, "."))
	best := ""
	for _, h := range hosts {
		if h.Type != store.HostTypeCustom || !h.Verified {
			continue
		}
		zone := strings.ToLower(strings.TrimSuffix(h.FQDN, "."))
		if zone == "" || zone == fqdn {
			continue
		}
		if strings.HasSuffix(fqdn, "."+zone) && len(zone) > len(best) {
			best = zone
		}
	}
	return best
}

func (s *Server) createCustomHostname(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeHostnamesWrite) {
		return
	}
	var body customHostnameRequest
	if !decode(w, r, &body) {
		return
	}
	if body.FQDN == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "missing_fields",
			"fqdn zorunlu")
		return
	}

	fqdn := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(body.FQDN)), ".")
	if err := domain.ValidateDomainMulti(fqdn, s.PlatformDomain, s.TenantHosts.Content()); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_domain", err.Error())
		return
	}

	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}

	if s.Entitlements != nil {
		if err := s.Entitlements.CanAddCustomDomain(r.Context(), tenantID); err != nil {
			writeEntitlementError(w, err)
			return
		}
	}

	// Tunel belirtilmisse bu kiraciya ait mi?
	if body.TunnelID != "" {
		if _, err := s.Store.GetTunnel(r.Context(), tenantID, body.TunnelID); err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, "tunnel_not_found",
				"belirtilen tunnel_id bulunamadi")
			return
		}
	}

	// Ust zone otomatik dogrulama: kullanici example.net'yi bir kez dogruladiysa,
	// api.example.net gibi alt alan adlarini DNS dogrulamasi olmadan hemen aktif et.
	// Ust zone'un TXT/CNAME denetimi zaten alan adi sahipligini kanitliyor.
	parentZone := ""
	if existing, lerr := s.Store.ListHostnames(r.Context(), tenantID); lerr == nil {
		parentZone = verifiedParentZone(existing, fqdn)
	}

	// Ayni kiracida baska projede kayitliysa acik mesaj: kullanici hangi
	// projede oldugunu gorsun (genel "zaten alinmis" yerine).
	// Ayni projede zaten varsa asagidaki genel 409 (hostname_taken) doner.
	curProject, _ := s.projectFor(r)
	if curProject == "" {
		if def, derr := s.Store.GetDefaultProject(r.Context(), tenantID); derr == nil {
			curProject = def.ID
		}
	}
	if existing, lerr := s.Store.ListHostnames(r.Context(), tenantID); lerr == nil {
		for _, ex := range existing {
			if ex.Type == store.HostTypeCustom && strings.EqualFold(ex.FQDN, fqdn) && ex.ProjectID != curProject {
				projName := ex.ProjectID
				if p, perr := s.Store.GetProjectByID(r.Context(), tenantID, ex.ProjectID); perr == nil {
					projName = p.Name
				}
				writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
					"code":       "hostname_in_other_project",
					"message":    fqdn + " bu organizasyonda '" + projName + "' projesinde zaten kayitli; o projede dogrulayin ya da oradan silip burada ekleyin",
					"project_id": ex.ProjectID,
					"project":    projName,
				}})
				return
			}
		}
	}

	verifyToken := "rpsh-verify-" + randomHex(8)
	projectID, _ := s.projectFor(r)
	h, err := s.Store.AddCustomHostnameWithProject(r.Context(), tenantID, body.TunnelID, fqdn, verifyToken, projectID)
	if errors.Is(err, store.ErrHostnameTaken) {
		writeJSONError(w, http.StatusConflict, "hostname_taken", fqdn+" zaten alinmis")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}

	s.autoScanHostname(r.Context(), fqdn)

	if parentZone != "" {
		if vh, verr := s.Store.VerifyHostname(r.Context(), tenantID, h.ID); verr == nil {
			h = vh
			s.tunnelsChanged() // yeni verified route'u anlik snapshot'a al
			s.pushTunnelClient(r.Context(), tenantID, h.TunnelID)
			dctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			pointed := domain.PointsToPlatform(dctx, nil, h.FQDN, s.PlatformDomain)
			cancel()
			resp := customHostnameResponse{
				Hostname:     h,
				Instructions: s.instructionsFor(r.Context(), h),
				AutoVerified: true,
				ParentZone:   parentZone,
				DNSPointed:   &pointed,
			}
			writeJSON(w, http.StatusCreated, resp)
			return
		}
		// Otomatik dogrulama basarisiz olursa normal DNS akisina dus.
	}

	resp := customHostnameResponse{
		Hostname:     h,
		Instructions: s.instructionsFor(r.Context(), h),
	}
	writeJSON(w, http.StatusCreated, resp)
}

type patchHostnameRequest struct {
	TunnelID *string `json:"tunnel_id"`
}

func (s *Server) patchHostname(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeHostnamesWrite) {
		return
	}
	var body patchHostnameRequest
	if !decode(w, r, &body) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant", "istek kiraci kapsami olmadan ulasti")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "missing_id", "hostname id eksik")
		return
	}

	var oldTunnelID string
	if prev, perr := s.Store.GetHostnameByID(r.Context(), tenantID, id); perr == nil {
		oldTunnelID = prev.TunnelID
	}

	if body.TunnelID == nil || *body.TunnelID == "" {
		// Detach
		if err := s.Store.DetachHostname(r.Context(), tenantID, id); err != nil {
			s.fail(w, err)
			return
		}
	} else {
		// Attach - check tunnel exists and belongs to tenant
		if _, err := s.Store.GetTunnel(r.Context(), tenantID, *body.TunnelID); err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, "tunnel_not_found", "belirtilen tunnel_id bulunamadi")
			return
		}
		if err := s.Store.AttachHostname(r.Context(), tenantID, id, *body.TunnelID); err != nil {
			s.fail(w, err)
			return
		}
	}

	s.tunnelsChanged()
	h, err := s.Store.GetHostnameByID(r.Context(), tenantID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.pushTunnelClient(r.Context(), tenantID, h.TunnelID)
	if oldTunnelID != h.TunnelID {
		s.pushTunnelClient(r.Context(), tenantID, oldTunnelID)
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) verifyHostname(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeHostnamesWrite) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}

	id := r.PathValue("id")
	h, err := s.Store.GetHostnameByID(r.Context(), tenantID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "not_found", "alan adi bulunamadi")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}

	if h.Type != store.HostTypeCustom {
		writeJSONError(w, http.StatusBadRequest, "not_custom_domain",
			"yalnizca ozel alan adlari dogrulanabilir")
		return
	}

	if h.Verified {
		writeJSON(w, http.StatusOK, h)
		return
	}

	verifier := s.DNSVerifier
	if verifier == nil {
		verifier = domain.NewNetDNSVerifier()
	}

	if err := domain.VerifyCustomDomain(r.Context(), h.FQDN, h.VerifyToken, s.PlatformDomain, verifier); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "verification_failed", err.Error())
		return
	}

	verifiedH, err := s.Store.VerifyHostname(r.Context(), tenantID, id)
	if errors.Is(err, store.ErrHostnameTaken) {
		writeJSONError(w, http.StatusConflict, "hostname_taken",
			h.FQDN+" baska bir kiracida zaten dogrulanmis")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}

	s.tunnelsChanged()
	s.pushTunnelClient(r.Context(), tenantID, verifiedH.TunnelID)
	writeJSON(w, http.StatusOK, verifiedH)
}

func (s *Server) deleteHostname(w http.ResponseWriter, r *http.Request) {
	if !requireScopeAny(w, r, ScopeHostnamesWrite, ScopeHostnamesDelete) {
		return
	}
	if !s.requirePrivilegedCaller(w, r) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	var tunnelID string
	if prev, perr := s.Store.GetHostnameByID(r.Context(), tenantID, r.PathValue("id")); perr == nil {
		tunnelID = prev.TunnelID
	}
	if err := s.Store.DeleteHostname(r.Context(), tenantID, r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	s.tunnelsChanged()
	s.pushTunnelClient(r.Context(), tenantID, tunnelID)
	w.WriteHeader(http.StatusNoContent)
}

// withHostnames, tunellere adlarini ekler.
//
// Adlar tunel satirinda tutulmaz; yonetim uclarinda cevabi zenginlestirmek
// icin ayrica okunur. Tek sorgu + gruplama: tunel basina sorgu (N+1) degil.
func (s *Server) withHostnames(r *http.Request, tenantID string, tunnels []store.Tunnel) ([]store.Tunnel, error) {
	if len(tunnels) == 0 {
		return tunnels, nil
	}
	names, err := s.Store.ListHostnames(r.Context(), tenantID)
	if err != nil {
		return nil, err
	}
	byTunnel := make(map[string][]store.Hostname, len(tunnels))
	for _, n := range names {
		byTunnel[n.TunnelID] = append(byTunnel[n.TunnelID], n)
	}
	for i := range tunnels {
		tunnels[i].Hostnames = byTunnel[tunnels[i].ID]
		s.decorateHostnames(tunnels[i].Hostnames)
	}
	return tunnels, nil
}
