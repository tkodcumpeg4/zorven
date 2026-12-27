package pgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// Otomatik ad: yalniz isaretli istemci, yalniz bir kez ve yalniz tuneli yokken bilgisayar adini alir;
// elle yeniden adlandirma otomatik isareti kaldirir. ZORVEN_TEST_PG_DSN yoksa atlanir.
func TestClientAutoNameAndRename(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	ten, _ := s.CreateTenant(ctx, "ad-kiraci")
	other, _ := s.CreateTenant(ctx, "ad-baska")
	name := func(id string) string {
		c, err := s.GetClient(ctx, ten.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		return c.Name
	}
	// elle adlandirilmis istemci: baglaninca adi degismez
	manual, _ := s.CreateClient(ctx, ten.ID, "ev-pc", "tid_ad_1", "h")
	if ok, err := s.ClaimAutoName(ctx, manual.ID, "desktop-abc"); err != nil || ok || name(manual.ID) != "ev-pc" {
		t.Fatalf("elle adli istemci degismemeli: ok=%v err=%v ad=%s", ok, err, name(manual.ID))
	}
	// otomatik adli: ilk baglantida alir, ikincide almaz
	auto, _ := s.CreateClient(ctx, ten.ID, "cihaz-k3f9a", "tid_ad_2", "h")
	if err := s.MarkClientNameAuto(ctx, auto.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ClaimAutoName(ctx, auto.ID, "desktop-abc"); err != nil || !ok || name(auto.ID) != "desktop-abc" {
		t.Fatalf("ilk baglantida bilgisayar adi alinmali: ok=%v err=%v ad=%s", ok, err, name(auto.ID))
	}
	if ok, _ := s.ClaimAutoName(ctx, auto.ID, "baska-ad"); ok || name(auto.ID) != "desktop-abc" {
		t.Fatalf("ikinci kez degismemeli: %s", name(auto.ID))
	}
	// otomatik adli ama tuneli var: adres degismesin diye ad korunur ve isaret kalkar
	withTun, _ := s.CreateClient(ctx, ten.ID, "cihaz-tunel", "tid_ad_3", "h")
	_ = s.MarkClientNameAuto(ctx, withTun.ID)
	if _, err := s.CreateTunnel(ctx, ten.ID, withTun.ID, "http://localhost:8000"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimAutoName(ctx, withTun.ID, "sunucu"); ok || name(withTun.ID) != "cihaz-tunel" {
		t.Fatalf("tuneli olan istemcinin adi degismemeli: %s", name(withTun.ID))
	}
	// elle yeniden adlandirma; sonrasinda otomatik ad uygulanmaz
	renamed, _ := s.CreateClient(ctx, ten.ID, "cihaz-zzzzz", "tid_ad_4", "h")
	_ = s.MarkClientNameAuto(ctx, renamed.ID)
	if err := s.RenameClient(ctx, ten.ID, renamed.ID, "benim-adim"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimAutoName(ctx, renamed.ID, "desktop-xyz"); ok || name(renamed.ID) != "benim-adim" {
		t.Fatalf("elle degistirilen ad korunmali: %s", name(renamed.ID))
	}
	// baska kiraci yeniden adlandiramaz
	if err := s.RenameClient(ctx, other.ID, renamed.ID, "ele-gecirildi"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("baska kiraci icin ErrNotFound bekleniyordu: %v", err)
	}
	if name(renamed.ID) != "benim-adim" {
		t.Fatal("baska kiraci adi degistirdi")
	}
}
