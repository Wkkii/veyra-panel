package service

import "time"

// Persisted login lockout, on top of the in-memory rate limiter in the web
// layer. The limiter slows guessing down; this stops it: ten consecutive
// failures from one address for one username lock that pair for fifteen
// minutes, and the lock survives a panel restart because it lives in the
// database. A successful login clears the count.

const (
	LoginLockoutThreshold = 10
	LoginLockoutFor       = 15 * time.Minute
)

// LoginLockedUntil reports when the lock for ip+username lifts, zero when
// not locked.
func (s *Service) LoginLockedUntil(ip, username string, now time.Time) (time.Time, error) {
	return s.st.LoginLockedUntil(ip, username, now)
}

// RecordLoginFailure counts a failed attempt; locked reports whether this
// failure engaged the lock.
func (s *Service) RecordLoginFailure(ip, username string, now time.Time) (bool, error) {
	return s.st.RecordLoginFailure(ip, username, now, LoginLockoutThreshold, LoginLockoutFor)
}

// ClearLoginFailures forgets the count after a successful login.
func (s *Service) ClearLoginFailures(ip, username string) error {
	return s.st.ClearLoginFailures(ip, username)
}
