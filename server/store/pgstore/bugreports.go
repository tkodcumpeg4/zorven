package pgstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tkodcumpeg4/zorven/server/store"
)

const bugCols = `r.id, r.title, r.description, r.email, r.source, r.version, r.platform, r.page, r.diagnostics,
	r.tenant_id, COALESCE((SELECT o."name" FROM "organization" o WHERE o."id" = r.tenant_id),
	(SELECT t.slug FROM tenants t WHERE t.id = r.tenant_id), ''),
	r.user_id, r.user_email, r.ip, r.user_agent, r.status, r.created_at, r.closed_at, r.updated_at`

// Okunmamis: karsi tarafin, bakanin son gorme anindan sonraki mesaji (bug_reports takma adi r).
const (
	bugUnreadReporter = `EXISTS (SELECT 1 FROM bug_report_messages m WHERE m.report_id = r.id AND m.author = 'admin'
		AND NOT m.internal AND m.created_at > COALESCE(r.reporter_seen_at, '-infinity'::timestamptz))`
	bugUnreadAdmin = `EXISTS (SELECT 1 FROM bug_report_messages m WHERE m.report_id = r.id AND m.author = 'reporter'
		AND m.created_at > COALESCE(r.admin_seen_at, '-infinity'::timestamptz))`
)

func scanBug(row pgx.Row, extra ...any) (store.BugReport, error) {
	var b store.BugReport
	err := row.Scan(append([]any{&b.ID, &b.Title, &b.Description, &b.Email, &b.Source, &b.Version, &b.Platform, &b.Page,
		&b.Diagnostics, &b.TenantID, &b.TenantName, &b.UserID, &b.UserEmail, &b.IP, &b.UserAgent, &b.Status,
		&b.CreatedAt, &b.ClosedAt, &b.UpdatedAt}, extra...)...)
	return b, err
}

// CreateBugReport, bildirimi "open" olarak kaydeder; kimlik ve tarih burada uretilir.
func (s *Store) CreateBugReport(ctx context.Context, b store.BugReport) (store.BugReport, error) {
	return scanBug(s.pool.QueryRow(ctx,
		`WITH r AS (
		   INSERT INTO bug_reports (id, title, description, email, source, version, platform, page, diagnostics,
		     tenant_id, user_id, user_email, ip, user_agent)
		   VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		   RETURNING *)
		 SELECT `+bugCols+` FROM r`,
		newID("bug"), b.Title, b.Description, b.Email, b.Source, b.Version, b.Platform, b.Page, b.Diagnostics,
		b.TenantID, b.UserID, b.UserEmail, b.IP, b.UserAgent))
}

// GetBugReport, tek bildirim; yoksa ErrNotFound.
func (s *Store) GetBugReport(ctx context.Context, id string) (store.BugReport, error) {
	b, err := scanBug(s.pool.QueryRow(ctx, `SELECT `+bugCols+` FROM bug_reports r WHERE r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return b, store.ErrNotFound
	}
	return b, err
}

// ListBugReportsPage, yonetici listesi (yeniden eskiye) ve toplam sayi.
func (s *Store) ListBugReportsPage(ctx context.Context, f store.BugReportFilter, pg store.Page) ([]store.BugReport, int, error) {
	const where = ` WHERE ($1 = '' OR r.status = $1) AND ($2 = '' OR r.title ILIKE $2 OR r.description ILIKE $2
		OR r.email ILIKE $2 OR r.user_email ILIKE $2)`
	like := ""
	if f.Query != "" {
		like = "%" + likeEscape(f.Query) + "%"
	}
	return s.bugPage(ctx, where, ` ORDER BY r.created_at DESC, r.id DESC`,
		`(SELECT count(*) FROM bug_report_messages m WHERE m.report_id = r.id), `+bugUnreadAdmin,
		pg, f.Status, like)
}

// ListUserBugReportsPage, yalniz bu kullanicinin gonderdigi bildirimler (son hareket once).
func (s *Store) ListUserBugReportsPage(ctx context.Context, userID, status string, pg store.Page) ([]store.BugReport, int, error) {
	// userID bos ise hicbir sey donmez (kimliksiz bildirimlerin sahibi yoktur).
	const where = ` WHERE $1 <> '' AND r.user_id = $1
		AND ($2 = '' OR ($2 = 'closed' AND r.status = 'closed') OR ($2 = 'open' AND r.status <> 'closed'))`
	return s.bugPage(ctx, where, ` ORDER BY r.updated_at DESC, r.id DESC`,
		`(SELECT count(*) FROM bug_report_messages m WHERE m.report_id = r.id AND NOT m.internal), `+bugUnreadReporter,
		pg, userID, status)
}

func (s *Store) bugPage(ctx context.Context, where, order, extra string, pg store.Page, args ...any) ([]store.BugReport, int, error) {
	total, err := s.countRows(ctx, `FROM bug_reports r`+where, args...)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+bugCols+`, `+extra+` FROM bug_reports r`+where+order+limitClause(pg), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []store.BugReport{}
	for rows.Next() {
		var n int
		var unread bool
		b, err := scanBug(rows, &n, &unread)
		if err != nil {
			return nil, 0, err
		}
		b.MessageCount, b.Unread = n, unread
		out = append(out, b)
	}
	return out, total, rows.Err()
}

// ListBugMessages, bildirimin yazismasi (eskiden yeniye).
func (s *Store) ListBugMessages(ctx context.Context, reportID string, includeInternal bool) ([]store.BugMessage, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, report_id, author, author_user_id, author_name, body, internal, created_at
		   FROM bug_report_messages WHERE report_id = $1 AND ($2 OR NOT internal)
		  ORDER BY created_at, id`, reportID, includeInternal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.BugMessage{}
	for rows.Next() {
		var m store.BugMessage
		if err := rows.Scan(&m.ID, &m.ReportID, &m.Author, &m.AuthorUserID, &m.AuthorName, &m.Body, &m.Internal, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// insertBugMessage: clock_timestamp, ayni islemdeki mesajlarin sirasi korunsun diye (now() sabittir).
func insertBugMessage(ctx context.Context, tx pgx.Tx, m store.BugMessage) (store.BugMessage, error) {
	m.ID = newID("bgm")
	err := tx.QueryRow(ctx,
		`INSERT INTO bug_report_messages (id, report_id, author, author_user_id, author_name, body, internal, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp()) RETURNING created_at`,
		m.ID, m.ReportID, m.Author, m.AuthorUserID, m.AuthorName, m.Body, m.Internal).Scan(&m.CreatedAt)
	return m, err
}

// lockBugStatus, bildirim satirini kilitleyip durumunu okur (durum gecisleri siraya girsin).
func lockBugStatus(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM bug_reports WHERE id = $1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", store.ErrNotFound
	}
	return status, err
}

func writeBugStatus(ctx context.Context, tx pgx.Tx, id, status, by string) error {
	_, err := tx.Exec(ctx,
		`UPDATE bug_reports SET status = $2, updated_at = clock_timestamp(),
		        closed_at = CASE WHEN $2 = 'closed' THEN COALESCE(closed_at, now()) END,
		        closed_by = CASE WHEN $2 = 'closed' THEN $3 ELSE '' END
		  WHERE id = $1`, id, status, by)
	return err
}

// AddBugMessage, mesaji (ve gerekiyorsa yeniden acmayi) tek islemde yazar.
func (s *Store) AddBugMessage(ctx context.Context, m store.BugMessage, reopen *store.BugMessage) (store.BugMessage, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return m, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	status, err := lockBugStatus(ctx, tx, m.ReportID)
	if err != nil {
		return m, false, err
	}
	saved, err := insertBugMessage(ctx, tx, m)
	if err != nil {
		return m, false, err
	}
	reopened := reopen != nil && status == "closed"
	if reopened {
		if err := writeBugStatus(ctx, tx, m.ReportID, "open", ""); err != nil {
			return m, false, err
		}
		if _, err := insertBugMessage(ctx, tx, *reopen); err != nil {
			return m, false, err
		}
	} else if !m.Internal {
		if _, err := tx.Exec(ctx, `UPDATE bug_reports SET updated_at = clock_timestamp() WHERE id = $1`, m.ReportID); err != nil {
			return m, false, err
		}
	}
	return saved, reopened, tx.Commit(ctx)
}

// SetBugReportStatus, durumu degistirir (ayni durum zararsiz, mesaj eklenmez).
func (s *Store) SetBugReportStatus(ctx context.Context, id, status, by string, note store.BugMessage) (store.BugReport, bool, error) {
	var none store.BugReport
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return none, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	old, err := lockBugStatus(ctx, tx, id)
	if err != nil {
		return none, false, err
	}
	changed := old != status
	if changed {
		if err := writeBugStatus(ctx, tx, id, status, by); err != nil {
			return none, false, err
		}
		note.ReportID = id
		if _, err := insertBugMessage(ctx, tx, note); err != nil {
			return none, false, err
		}
	}
	b, err := scanBug(tx.QueryRow(ctx, `SELECT `+bugCols+` FROM bug_reports r WHERE r.id = $1`, id))
	if err != nil {
		return none, false, err
	}
	return b, changed, tx.Commit(ctx)
}

// MarkBugReportSeen, ilgili *_seen_at alanlarini simdiye ceker.
func (s *Store) MarkBugReportSeen(ctx context.Context, id string, reporter, admin bool) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE bug_reports SET
		        reporter_seen_at = CASE WHEN $2 THEN clock_timestamp() ELSE reporter_seen_at END,
		        admin_seen_at = CASE WHEN $3 THEN clock_timestamp() ELSE admin_seen_at END
		  WHERE id = $1`, id, reporter, admin)
	return err
}

// BugUnreadCounts, menu rozeti sayilari.
func (s *Store) BugUnreadCounts(ctx context.Context, userID string, includeAdmin bool) (mine, admin int, err error) {
	if userID != "" {
		if mine, err = s.countRows(ctx, `FROM bug_reports r WHERE r.user_id = $1 AND `+bugUnreadReporter, userID); err != nil {
			return 0, 0, err
		}
	}
	if includeAdmin {
		admin, err = s.countRows(ctx, `FROM bug_reports r WHERE `+bugUnreadAdmin)
	}
	return mine, admin, err
}

// PruneBugReports, before'dan once KAPATILMIS hata bildirimlerini siler (mesajlar ON DELETE CASCADE ile gider).
// Acik ve islemdeki bildirimlere dokunmaz.
func (s *Store) PruneBugReports(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM bug_reports WHERE status = 'closed' AND closed_at IS NOT NULL AND closed_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// likeEscape, ILIKE kalibinda %, _ ve \ karakterlerini kacirir.
func likeEscape(q string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
}
