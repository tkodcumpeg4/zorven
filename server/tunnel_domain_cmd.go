package main

// `zorven-server tunnel-domain-report`: ZORVEN_TUNNEL_DOMAIN acilmadan once rezerve etiketli adlari listeler
// (docs/tunel-alan-adi-gecisi.md). Yalniz okur; veritabanini degistirmez. Ayni rapor yonetici API'sinde de vardir:
// GET /api/v1/admin/tunnel-domain/report?domain=...

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
)

func tunnelDomainReportCmd() *cobra.Command {
	var domain, platform string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "tunnel-domain-report",
		Short: "Kiraci icerik alani (ZORVEN_TUNNEL_DOMAIN) acilmadan once rezerve etiketli adlari raporlar",
		Example: `  zorven-server tunnel-domain-report --domain zorven.dev
  ZORVEN_PLATFORM_DOMAIN=zorven.app zorven-server tunnel-domain-report --domain zorven.dev --json`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plat := firstNonEmpty(platform, os.Getenv("ZORVEN_PLATFORM_DOMAIN"))
			dom := firstNonEmpty(domain, os.Getenv("ZORVEN_TUNNEL_DOMAIN"))
			if dom == "" {
				return errors.New("--domain (ya da ZORVEN_TUNNEL_DOMAIN) gerekli")
			}
			m, err := tenanthost.New(plat, dom)
			if err != nil {
				return err
			}
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()
			hosts, err := st.AdminListAllHostnames(cmd.Context())
			if err != nil {
				return err
			}
			var names []tenanthost.Entry
			for _, h := range hosts {
				if h.Type == store.HostTypeCustom {
					continue
				}
				names = append(names, tenanthost.Entry{FQDN: h.FQDN, Type: h.Type, Tenant: h.TenantSlug})
			}
			rep := m.BuildReport(names)
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(rep)
			}
			fmt.Printf("Icerik alani: %s   denetlenen ad: %d\n", rep.Content, rep.Checked)
			for _, r := range rep.Reserved {
				fmt.Printf("REZERVE  %s (kiraci %s): icerik alaninda cozulmez, platform adi gosterilir.\n", r.FQDN, r.Tenant)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&domain, "domain", "", "icerik alani adayi (ornek zorven.dev; bos ise ZORVEN_TUNNEL_DOMAIN)")
	cmd.Flags().StringVar(&platform, "platform-domain", "", "platform alan adi (bos ise ZORVEN_PLATFORM_DOMAIN)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON cikti")
	return cmd
}
