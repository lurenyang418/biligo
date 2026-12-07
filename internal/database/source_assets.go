package database

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
)

// Inventory before creating destination links: a destination may be nested in
// the old directory, and walking after publication would discover our own links.
func (r *sourceRelocation) directoryAssets(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32,
	paths []sourceMediaPath, shared map[string]bool) (map[string]bool, error) {
	protected := make(map[string]bool)
	for _, table := range []string{"favorite", "collection", "submission", "watch_later", "video_source"} {
		query := "SELECT path FROM " + table
		var args []any
		if table == kind.table() {
			query += " WHERE NOT (id=?" + kind.sourceScope() + ")"
			args = append(args, id)
		}
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return nil, err
			}
			if name, ok := mediaRelativePath(r.abs, name); ok {
				protected[name] = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	for name := range shared {
		protected[name] = true
	}
	assets := make(map[string]bool)
	seen := make(map[string]bool)
	for _, row := range paths {
		if row.videoPath == "" || seen[row.videoPath] {
			continue
		}
		seen[row.videoPath] = true
		from, _, err := r.translate(row.videoPath)
		if err != nil {
			return nil, err
		}
		info, err := optionalMediaEntry(r.root, from)
		if err != nil {
			return nil, err
		}
		if info == nil || !info.IsDir() {
			continue
		}
		if !directoryChainIsPlain(r.root, from) {
			return nil, ErrSourcePathConflict
		}
		err = fs.WalkDir(r.root.FS(), filepath.ToSlash(from), func(name string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return ErrSourcePathConflict
			}
			local := filepath.FromSlash(name)
			retain := false
			for path := range protected {
				if _, under := pathUnder(path, local); under {
					retain = true
					break
				}
			}
			assets[local] = assets[local] || retain
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return assets, nil
}

func (r *sourceRelocation) linkDirectoryAssets(ctx context.Context, assets map[string]bool) error {
	for from, retain := range assets {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Registered media and sidecars have their own sharing decisions.
		if r.files[from] != nil {
			continue
		}
		_, to, err := r.translate(from)
		if err != nil {
			return err
		}
		if err := r.link(from, to, retain); err != nil {
			return err
		}
	}
	return nil
}
