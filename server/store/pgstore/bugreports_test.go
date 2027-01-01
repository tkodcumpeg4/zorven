package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// Hata bildirimi yazismasi (0170). ZORVEN_TEST_PG_DSN yoksa freshStore atlar.
func TestBugReportThreads(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, `DELETE FROM bug_reports`); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	b, err := s.CreateBugReport(ctx, store.BugReport{Title: "Yuzde %100 hata", Description: "uzun aciklama", Source: "panel", UserID: "usr_1", UserEmail: "a@example.com"})
	must(err)
	_, err = s.CreateBugReport(ctx, store.BugReport{Title: "Baska", Description: "uzun aciklama", Source: "site"})
	must(err)
	if b.UpdatedAt.IsZero() {
		t.Fatal("updated_at bos")
	}

	for q, want := range map[string]int{"": 2, "%100": 1, "_": 0, "A@EXAMPLE": 1, "aciklama": 2} {
		_, total, err := s.ListBugReportsPage(ctx, store.BugReportFilter{Query: q}, store.Page{Limit: 10})
		must(err)
		if total != want {
			t.Errorf("q=%q: %d, beklenen %d", q, total, want)
		}
	}

	_, _, err = s.AddBugMessage(ctx, store.BugMessage{ReportID: b.ID, Author: "admin", Body: "ic", Internal: true}, nil)
	must(err)
	after, err := s.GetBugReport(ctx, b.ID)
	must(err)
	mine, _, err := s.BugUnreadCounts(ctx, "usr_1", false)
	must(err)
	if !after.UpdatedAt.Equal(b.UpdatedAt) || mine != 0 {
		t.Errorf("ic not: updated_at=%v mine=%d", after.UpdatedAt, mine)
	}
	_, _, err = s.AddBugMessage(ctx, store.BugMessage{ReportID: b.ID, Author: "admin", Body: "yanit"}, nil)
	must(err)
	mine, _, err = s.BugUnreadCounts(ctx, "usr_1", false)
	must(err)
	list, total, err := s.ListUserBugReportsPage(ctx, "usr_1", "open", store.Page{Limit: 10})
	must(err)
	if mine != 1 || total != 1 || !list[0].Unread || list[0].MessageCount != 1 {
		t.Errorf("mine=%d list=%+v", mine, list)
	}
	must(s.MarkBugReportSeen(ctx, b.ID, true, false))
	if mine, _, _ = s.BugUnreadCounts(ctx, "usr_1", false); mine != 0 {
		t.Errorf("okundu: %d", mine)
	}
	if _, total, _ := s.ListUserBugReportsPage(ctx, "", "", store.Page{}); total != 0 {
		t.Errorf("bos kullanici: %d", total)
	}

	note := store.BugMessage{Author: "system", Body: "Durum: Kapalı"}
	got, changed, err := s.SetBugReportStatus(ctx, b.ID, "closed", "a@example.com", note)
	must(err)
	if !changed || got.Status != "closed" || got.ClosedAt == nil {
		t.Fatalf("kapat: %v %+v", changed, got)
	}
	if _, changed, err = s.SetBugReportStatus(ctx, b.ID, "closed", "x", note); err != nil || changed {
		t.Errorf("tekrar: %v %v", changed, err)
	}
	reopen := store.BugMessage{ReportID: b.ID, Author: "system", Body: "Durum: Açık"}
	_, reopened, err := s.AddBugMessage(ctx, store.BugMessage{ReportID: b.ID, Author: "reporter", Body: "hala"}, &reopen)
	must(err)
	got, err = s.GetBugReport(ctx, b.ID)
	must(err)
	if !reopened || got.Status != "open" || got.ClosedAt != nil {
		t.Errorf("yeniden acma: %v %+v", reopened, got)
	}
	msgs, err := s.ListBugMessages(ctx, b.ID, true)
	must(err)
	if len(msgs) != 5 || msgs[3].Body != "hala" || msgs[4].Body != "Durum: Açık" {
		t.Errorf("sira: %+v", msgs)
	}
	if pub, _ := s.ListBugMessages(ctx, b.ID, false); len(pub) != 4 {
		t.Errorf("ic not suzulmeli: %d", len(pub))
	}
	if _, admin, _ := s.BugUnreadCounts(ctx, "", true); admin != 1 {
		t.Errorf("yonetici okunmamis: %d", admin)
	}

	if _, err := s.GetBugReport(ctx, "bug_yok"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("yok: %v", err)
	}
	if _, _, err := s.AddBugMessage(ctx, store.BugMessage{ReportID: "bug_yok", Author: "admin", Body: "x"}, nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("yok mesaj: %v", err)
	}
	if _, _, err := s.SetBugReportStatus(ctx, "bug_yok", "open", "", note); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("yok durum: %v", err)
	}
}

// Kapatilali saklama suresi gecen bildirimler yazismasiyla silinir; acik ve yeni kapatilanlar kalir.
func TestPruneBugReports(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, `DELETE FROM bug_reports`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO bug_reports (id, title, description, source, status, created_at, closed_at) VALUES
		('bug_eski', 'a', 'aciklama metni', 'site', 'closed', now() - interval '500 days', now() - interval '400 days'),
		('bug_yeni', 'b', 'aciklama metni', 'site', 'closed', now() - interval '500 days', now() - interval '10 days'),
		('bug_acik', 'c', 'aciklama metni', 'site', 'open', now() - interval '500 days', NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO bug_report_messages (id, report_id, author, body) VALUES ('bgm_eski', 'bug_eski', 'admin', 'x')`); err != nil {
		t.Fatal(err)
	}
	n, err := s.PruneBugReports(ctx, time.Now().Add(-BugReportRetentionDays*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("silinen %d, %v", n, err)
	}
	var left, msgs int
	if err := s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM bug_reports), (SELECT count(*) FROM bug_report_messages)`).Scan(&left, &msgs); err != nil {
		t.Fatal(err)
	}
	if left != 2 || msgs != 0 {
		t.Fatalf("kalan bildirim %d, mesaj %d", left, msgs)
	}
}
