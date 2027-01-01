package store

import "time"

// BugReport, site/panel/istemciden gelen hata bildirimi.
type BugReport struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Email       string     `json:"email"`
	Source      string     `json:"source"` // site|panel|cli|desktop
	Version     string     `json:"version"`
	Platform    string     `json:"platform"`
	Page        string     `json:"page"`
	Diagnostics string     `json:"diagnostics"`
	TenantID    string     `json:"tenant_id"`
	TenantName  string     `json:"tenant_name"`
	UserID      string     `json:"-"`
	UserEmail   string     `json:"user_email"`
	IP          string     `json:"ip"`
	UserAgent   string     `json:"user_agent"`
	Status      string     `json:"status"` // open|in_progress|closed
	CreatedAt   time.Time  `json:"created_at"`
	ClosedAt    *time.Time `json:"closed_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	// MessageCount ve Unread bakana goredir (liste/ayrinti doldurur).
	MessageCount int  `json:"message_count"`
	Unread       bool `json:"unread"`
}

// BugMessage, hata bildirimi yazismasindaki bir satir.
type BugMessage struct {
	ID           string    `json:"id"`
	ReportID     string    `json:"-"`
	Author       string    `json:"author"` // admin|reporter|system
	AuthorUserID string    `json:"-"`
	AuthorName   string    `json:"author_name"`
	Body         string    `json:"body"`
	Internal     bool      `json:"internal"`
	CreatedAt    time.Time `json:"created_at"`
}

// BugReportFilter, yonetici listesi suzgeci; bos alan = suzme yok.
type BugReportFilter struct {
	Status string // open|in_progress|closed|""
	Query  string // baslik, aciklama, e-posta
}
