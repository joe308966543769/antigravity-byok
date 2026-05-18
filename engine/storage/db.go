package storage

import (
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// UsageRecord represents a single token usage log entry.
type UsageRecord struct {
	Provider             string
	TargetModelName      string
	AntigravityModelName string
	RequestType          string
	PromptTokens         int
	CandidateTokens      int
	Timestamp            time.Time
}

// UsageSummary holds aggregated usage data.
type UsageSummary struct {
	Provider        string `json:"provider"`
	TargetModel     string `json:"target_model"`
	PromptTokens    int    `json:"prompt_tokens"`
	CandidateTokens int    `json:"candidate_tokens"`
	TotalRequests   int    `json:"total_requests"`
}

// DB wraps SQLite access for token usage logging.
type DB struct {
	db   *sql.DB
	mu   sync.Mutex
	quit chan struct{}
	wg   sync.WaitGroup
	ch   chan UsageRecord
}

// NewDB opens (or creates) the SQLite database at dbPath.
func NewDB(dbPath string) (*DB, error) {
	sqlDB, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	// Create table if not exists.
	_, err = sqlDB.Exec(`
		CREATE TABLE IF NOT EXISTS token_usage_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			provider TEXT NOT NULL,
			target_model_name TEXT NOT NULL,
			antigravity_model_name TEXT NOT NULL DEFAULT '',
			request_type TEXT NOT NULL DEFAULT 'chat',
			prompt_tokens INTEGER NOT NULL DEFAULT 0,
			candidate_tokens INTEGER NOT NULL DEFAULT 0,
			timestamp DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_usage_timestamp ON token_usage_logs(timestamp);
		CREATE INDEX IF NOT EXISTS idx_usage_provider ON token_usage_logs(provider);
	`)
	if err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("create table: %w", err)
	}

	d := &DB{
		db:   sqlDB,
		quit: make(chan struct{}),
		ch:   make(chan UsageRecord, 256),
	}
	d.wg.Add(1)
	go d.startWriter()
	return d, nil
}

// startWriter is a background goroutine that batches writes to SQLite.
func (d *DB) startWriter() {
	defer d.wg.Done()
	for {
		select {
		case rec := <-d.ch:
			d.insertRecord(rec)
		case <-d.quit:
			// Drain remaining records.
			for {
				select {
				case rec := <-d.ch:
					d.insertRecord(rec)
				default:
					return
				}
			}
		}
	}
}

func (d *DB) insertRecord(rec UsageRecord) {
	_, err := d.db.Exec(
		`INSERT INTO token_usage_logs (provider, target_model_name, antigravity_model_name, request_type, prompt_tokens, candidate_tokens, timestamp)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		rec.Provider, rec.TargetModelName, rec.AntigravityModelName,
		rec.RequestType, rec.PromptTokens, rec.CandidateTokens, rec.Timestamp.UTC().Format(time.RFC3339),
	)
	if err != nil {
		log.Printf("[storage] insert error: %v", err)
	}
}

// RecordUsage asynchronously writes a usage record.
func (d *DB) RecordUsage(rec UsageRecord) {
	select {
	case d.ch <- rec:
	default:
		log.Printf("[storage] usage channel full, dropping record")
	}
}

// Close flushes pending writes and closes the database.
func (d *DB) Close() error {
	close(d.quit)
	d.wg.Wait()
	return d.db.Close()
}

// QueryUsage returns aggregated usage by provider + model for the given time range.
func (d *DB) QueryUsage(rangeType string) ([]UsageSummary, error) {
	var since time.Time
	now := time.Now()
	switch rangeType {
	case "month":
		since = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	default: // "day"
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}

	rows, err := d.db.Query(`
		SELECT provider, target_model_name,
			   SUM(prompt_tokens), SUM(candidate_tokens), COUNT(*)
		FROM token_usage_logs
		WHERE timestamp >= ?
		GROUP BY provider, target_model_name
		ORDER BY SUM(prompt_tokens + candidate_tokens) DESC
	`, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []UsageSummary
	for rows.Next() {
		var s UsageSummary
		if err := rows.Scan(&s.Provider, &s.TargetModel, &s.PromptTokens, &s.CandidateTokens, &s.TotalRequests); err != nil {
			continue
		}
		results = append(results, s)
	}
	return results, nil
}

// DailyUsage holds aggregated usage for a single day.
type DailyUsage struct {
	Date            string `json:"date"`
	PromptTokens    int    `json:"prompt_tokens"`
	CandidateTokens int    `json:"candidate_tokens"`
	TotalRequests   int    `json:"total_requests"`
}

// QueryDailyUsage returns per-day aggregated usage for the last N days.
func (d *DB) QueryDailyUsage(days int) ([]DailyUsage, error) {
	since := time.Now().AddDate(0, 0, -days)
	rows, err := d.db.Query(`
		SELECT DATE(timestamp) as day,
			   SUM(prompt_tokens), SUM(candidate_tokens), COUNT(*)
		FROM token_usage_logs
		WHERE timestamp >= ?
		GROUP BY day
		ORDER BY day ASC
	`, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []DailyUsage
	for rows.Next() {
		var du DailyUsage
		if err := rows.Scan(&du.Date, &du.PromptTokens, &du.CandidateTokens, &du.TotalRequests); err != nil {
			continue
		}
		results = append(results, du)
	}
	return results, nil
}

// TodaySummary returns total tokens for today.
func (d *DB) TodaySummary() (prompt int, candidate int, err error) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	err = d.db.QueryRow(`
		SELECT COALESCE(SUM(prompt_tokens), 0), COALESCE(SUM(candidate_tokens), 0)
		FROM token_usage_logs
		WHERE timestamp >= ?
	`, today.UTC().Format(time.RFC3339)).Scan(&prompt, &candidate)
	return
}
