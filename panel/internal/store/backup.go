package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BackupTo writes a consistent snapshot of the database to path using
// VACUUM INTO, which is safe while the panel is running and produces a
// single file with no WAL sidecar. The file is created 0600: it contains
// every credential hash and subscription token the panel holds.
func (s *Store) BackupTo(path string) error {
	// VACUUM INTO does not take a bound parameter for the filename in every
	// SQLite version, so the path is quoted as a literal. It is always a
	// path this process generated, never user input; the escaping is belt
	// and braces.
	quoted := "'" + strings.ReplaceAll(path, "'", "''") + "'"
	if _, err := s.db.Exec("VACUUM INTO " + quoted); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return os.Chmod(path, 0o600)
}

// BackupTemp writes a snapshot into a fresh temp file and returns its path.
// The caller owns removing it.
func (s *Store) BackupTemp() (string, error) {
	dir, err := os.MkdirTemp("", "veyra-backup-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "skysbx.db")
	if err := s.BackupTo(path); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return path, nil
}
