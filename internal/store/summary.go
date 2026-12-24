package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SetSummary keeps the summary of a session as it was at its last activity, of.
func (s *Store) SetSummary(ctx context.Context, id string, of time.Time, summary string, keywords []string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		all := strings.Join(keywords, "\n")
		if _, err := tx.ExecContext(ctx, `INSERT INTO kept (session_id, summary, keywords, summary_of) VALUES (?, ?, ?, ?)
			ON CONFLICT (session_id) DO UPDATE SET summary = excluded.summary, keywords = excluded.keywords,
				summary_of = excluded.summary_of, failure_of = NULL, failures = 0`, id, summary, all, of.Unix()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE search SET summary = ?, keywords = ? WHERE rowid = (SELECT num FROM sessions WHERE id = ?)",
			fold(summary), fold(all), id)
		return err
	})
	if err != nil {
		return fmt.Errorf("keep summary: %w", err)
	}
	return nil
}

// Summarized reports whether a session has a summary that is up to date.
func (s *Store) Summarized(ctx context.Context, id string) (done bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT ifnull(k.summary_of >= s.active_at, 0)
		FROM sessions s LEFT JOIN kept k ON k.session_id = s.id WHERE s.id = ?`, id).Scan(&done)
	if err != nil {
		return false, fmt.Errorf("read index: %w", err)
	}
	return done, nil
}

// SummaryFailed notes that a session could not be summarized. blamed tells
// whether the session itself seems to be the cause. Such a failure weighs more,
// but the others count too: the true cause is not always known.
func (s *Store) SummaryFailed(ctx context.Context, id string, of time.Time, blamed bool) error {
	weight := 1
	if blamed {
		weight = maxFailures / 3
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO kept (session_id, failure_of, failed_at, failures) VALUES (?, ?, ?, ?)
		ON CONFLICT (session_id) DO UPDATE SET failed_at = excluded.failed_at, failure_of = excluded.failure_of,
			failures = CASE WHEN failure_of = excluded.failure_of THEN failures ELSE 0 END + excluded.failures`, id, of.Unix(), time.Now().Unix(), weight); err != nil {
		return fmt.Errorf("note failure: %w", err)
	}
	return nil
}

// A summary that failed is tried again later, but not forever.
const (
	retryAfter  = time.Hour
	maxFailures = 24 // by weight
)

// ToSummarize returns the sessions that changed since their summary, or have
// none. The most recent come first, then those that failed. They were last
// active between the two times; after may be zero. Unless again is set, those
// that failed lately or often are left out.
func (s *Store) ToSummarize(ctx context.Context, after, before time.Time, again bool) ([]Session, error) {
	var from int64
	if !after.IsZero() {
		from = after.Unix()
	}
	return s.query(ctx, columns+`WHERE s.listed AND s.active_at >= ? AND s.active_at < ? AND (k.summary_of IS NULL OR k.summary_of < s.active_at)
		AND (? OR k.failure_of IS NOT s.active_at OR k.failures < ? AND k.failed_at < ?)
		ORDER BY k.failure_of IS s.active_at, s.active_at DESC, s.id`, from, before.Unix(), again, maxFailures, time.Now().Add(-retryAfter).Unix())
}

// Pause keeps automatic summaries from using an account for a while.
func (s *Store) Pause(ctx context.Context, account string, until time.Time) error {
	if _, err := s.db.ExecContext(ctx, "INSERT INTO pauses (account, until) VALUES (?, ?) ON CONFLICT (account) DO UPDATE SET until = excluded.until",
		account, until.Unix()); err != nil {
		return fmt.Errorf("pause account: %w", err)
	}
	return nil
}

// Paused reports whether an account is paused.
func (s *Store) Paused(ctx context.Context, account string) (paused bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pauses WHERE account = ? AND until > ?)", account, time.Now().Unix()).Scan(&paused)
	if err != nil {
		return false, fmt.Errorf("read index: %w", err)
	}
	return paused, nil
}

// Setting is a number kept with the index.
type Setting string

const (
	AutoSince Setting = "auto_since" // when automatic summaries were turned on, in Unix seconds
	MaxUsage  Setting = "max_usage"  // share of the quota from which none is made, in percent
	LastPass  Setting = "last_pass"  // when summaries were last made, in Unix seconds
	// HideLimits is set when the board must not show the limits of the accounts.
	HideLimits Setting = "hide_limits"
)

// Setting returns a setting, and whether it is set.
func (s *Store) Setting(ctx context.Context, name Setting) (value int64, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name = ?", name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read setting: %w", err)
	}
	return value, true, nil
}

// Set changes a setting.
func (s *Store) Set(ctx context.Context, name Setting, value int64) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value", name, value)
	if err != nil {
		return fmt.Errorf("change setting: %w", err)
	}
	return nil
}

// Unset removes a setting.
func (s *Store) Unset(ctx context.Context, name Setting) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM settings WHERE name = ?", name); err != nil {
		return fmt.Errorf("change setting: %w", err)
	}
	return nil
}
