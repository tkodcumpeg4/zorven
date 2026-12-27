package pgstore

// Cihaz ozellikleri (0165). ZORVEN_TEST_PG_DSN yoksa freshStore atlar.

import (
	"context"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/store"
)

func TestMigration0165Rerunnable(t *testing.T) {
	s := freshStore(t)
	sql, err := migrationFS.ReadFile("migrations/0165_device_specs_telemetry.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(sql) > 3 && string(sql[:3]) == "\xef\xbb\xbf" {
		t.Fatal("BOM olmamali")
	}
	for range 2 {
		if _, err := s.pool.Exec(context.Background(), string(sql)); err != nil {
			t.Fatalf("yeniden calistirma: %v", err)
		}
	}
}

func TestClientSpecsSetClearAndTenantScope(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	c, err := s.CreateClient(ctx, store.DefaultTenantID, "m1", "tid1", "h")
	if err != nil {
		t.Fatal(err)
	}
	sp := &store.ClientSpecs{OSName: "Ubuntu", CPUThreads: 8, GPUs: []string{"g"}}
	// Baska kiraci kimligiyle yazilamaz.
	if err := s.SetClientSpecs(ctx, "ten_baska", c.ID, sp); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetClient(ctx, store.DefaultTenantID, c.ID); got.Specs != nil || got.SpecsAt != nil {
		t.Fatalf("baska kiraci yazdi: %+v", got.Specs)
	}
	if err := s.SetClientSpecs(ctx, store.DefaultTenantID, c.ID, sp); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListClients(ctx, store.DefaultTenantID)
	if err != nil || len(list) != 1 || list[0].Specs == nil || list[0].Specs.CPUThreads != 8 || list[0].SpecsAt == nil {
		t.Fatalf("okuma: %v %+v", err, list)
	}
	if err := s.SetClientSpecs(ctx, store.DefaultTenantID, c.ID, nil); err != nil {
		t.Fatal(err)
	}
	var nulls bool
	if err := s.pool.QueryRow(ctx, `SELECT specs IS NULL AND specs_at IS NULL FROM clients WHERE id=$1`, c.ID).Scan(&nulls); err != nil || !nulls {
		t.Fatalf("silme: %v %v", nulls, err)
	}
}
