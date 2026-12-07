package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var ErrSnapshotExists = errors.New("database snapshot destination already exists")

// SnapshotDatabase creates a SQLite-consistent copy of source, including
// committed WAL data. A copy becomes visible at output only after validation.
func SnapshotDatabase(ctx context.Context, source, output string) (DatabaseReport, error) {
	source, err := existingDatabase(source)
	if err != nil {
		return DatabaseReport{}, err
	}
	if strings.TrimSpace(output) == "" {
		return DatabaseReport{}, errors.New("snapshot output path is required")
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return DatabaseReport{}, err
	}
	if _, err := os.Lstat(output); err == nil {
		return DatabaseReport{}, ErrSnapshotExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return DatabaseReport{}, err
	}

	parent := filepath.Dir(output)
	stage, err := os.MkdirTemp(parent, ".biligo-snapshot-")
	if err != nil {
		return DatabaseReport{}, err
	}
	defer os.RemoveAll(stage)
	copyPath := filepath.Join(stage, "snapshot.sqlite")
	file, err := os.OpenFile(copyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return DatabaseReport{}, err
	}
	if err := file.Close(); err != nil {
		return DatabaseReport{}, err
	}
	if err := copyDatabase(ctx, source, copyPath); err != nil {
		return DatabaseReport{}, fmt.Errorf("copy SQLite database: %w", err)
	}
	if err := normalizeSnapshot(ctx, copyPath); err != nil {
		return DatabaseReport{}, fmt.Errorf("finalize SQLite snapshot: %w", err)
	}
	report, err := InspectDatabase(ctx, copyPath)
	if err != nil {
		return report, err
	}
	if !report.IntegrityOK {
		return report, ErrSnapshotIntegrity
	}

	file, err = os.OpenFile(copyPath, os.O_RDWR, 0)
	if err != nil {
		return report, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return report, err
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := os.Link(copyPath, output); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return report, ErrSnapshotExists
		}
		return report, fmt.Errorf("publish SQLite snapshot: %w", err)
	}
	dir, err := os.Open(parent)
	if err != nil {
		return report, err
	}
	return report, errors.Join(dir.Sync(), dir.Close())
}

func copyDatabase(ctx context.Context, source, destination string) error {
	db, err := openSQL(source, true)
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	u := url.URL{Scheme: "file", Path: destination, RawQuery: "_pragma=busy_timeout(5000)"}
	return conn.Raw(func(driver any) (err error) {
		copier, ok := driver.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite driver does not expose backup API")
		}
		backup, err := copier.NewBackup(u.String())
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, backup.Finish()) }()
		for attempt := 0; ; {
			if err := ctx.Err(); err != nil {
				return err
			}
			more, err := backup.Step(128)
			if err != nil {
				var sqliteErr *sqlite.Error
				if !errors.As(err, &sqliteErr) || (sqliteErr.Code()&255 != sqlite3.SQLITE_BUSY && sqliteErr.Code()&255 != sqlite3.SQLITE_LOCKED) || attempt >= 5 {
					return err
				}
				attempt++
				timer := time.NewTimer(50 * time.Millisecond * time.Duration(attempt))
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
					continue
				}
			}
			attempt = 0
			if !more {
				return nil
			}
		}
	})
}

func normalizeSnapshot(ctx context.Context, path string) error {
	// The persistent WAL bit can be inherited by a backup. Normalize the
	// private copy to DELETE so it can be distributed as one file.
	db, err := openSQL(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("unexpected journal mode %q", mode)
	}
	return nil
}
