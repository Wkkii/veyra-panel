package store

import (
	"database/sql"
	"time"
)

// Login lockout state, persisted so restarting the panel does not hand an
// attacker a fresh set of guesses. Keyed by source IP and username together:
// locking by username alone would let anyone lock the administrator out from
// anywhere, and by IP alone one shared NAT address would lock everyone.

// LoginLockedUntil returns when the lock for ip+username lifts, or the zero
// time when there is no active lock.
func (s *Store) LoginLockedUntil(ip, username string, now time.Time) (time.Time, error) {
	var until int64
	err := s.db.QueryRow(
		`SELECT locked_until FROM login_failures WHERE ip = ? AND username = ?`,
		ip, username).Scan(&until)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if until <= now.Unix() {
		return time.Time{}, nil
	}
	return time.Unix(until, 0), nil
}

// RecordLoginFailure counts one more consecutive failure and, once the count
// reaches threshold, locks ip+username for lockFor. It reports whether this
// failure engaged the lock. A failure recorded after a previous lock has
// expired starts a fresh count, so one typo a month later is not a lockout.
func (s *Store) RecordLoginFailure(ip, username string, now time.Time, threshold int, lockFor time.Duration) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var failures int
	var lockedUntil int64
	err = tx.QueryRow(
		`SELECT failures, locked_until FROM login_failures WHERE ip = ? AND username = ?`,
		ip, username).Scan(&failures, &lockedUntil)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	if lockedUntil > 0 && lockedUntil <= now.Unix() {
		// The previous lock ran out; the slate is clean again.
		failures, lockedUntil = 0, 0
	}
	failures++
	locked := false
	if failures >= threshold {
		lockedUntil = now.Add(lockFor).Unix()
		locked = true
	}
	if _, err := tx.Exec(
		`INSERT INTO login_failures (ip, username, failures, locked_until, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(ip, username) DO UPDATE SET
			failures = excluded.failures,
			locked_until = excluded.locked_until,
			updated_at = excluded.updated_at`,
		ip, username, failures, lockedUntil, now.Unix()); err != nil {
		return false, err
	}
	// Opportunistic prune: rows untouched for a day and not locked are dead
	// weight, and an attacker spraying usernames should not grow the table
	// without bound.
	if _, err := tx.Exec(
		`DELETE FROM login_failures WHERE updated_at < ? AND locked_until <= ?`,
		now.Add(-24*time.Hour).Unix(), now.Unix()); err != nil {
		return false, err
	}
	return locked, tx.Commit()
}

// ClearLoginFailures forgets the failure count after a successful login.
func (s *Store) ClearLoginFailures(ip, username string) error {
	_, err := s.db.Exec(
		`DELETE FROM login_failures WHERE ip = ? AND username = ?`, ip, username)
	return err
}
