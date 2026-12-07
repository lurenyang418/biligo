package database

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type relocatedFile struct {
	from, to        string
	info            fs.FileInfo
	created, retain bool
}

type sourceRelocation struct {
	root                  *os.Root
	abs, old, destination string
	files                 map[string]*relocatedFile
	parents               map[string]bool
	changedVideos         map[int32]bool
	keepLinks             bool
}

func newSourceRelocation(root *os.Root, abs, old, destination string) *sourceRelocation {
	return &sourceRelocation{root: root, abs: abs, old: old, destination: destination,
		files: make(map[string]*relocatedFile), parents: make(map[string]bool), changedVideos: make(map[int32]bool)}
}

func (r *sourceRelocation) apply(ctx context.Context, tx *sql.Tx, paths []sourceMediaPath, kind ScanSourceKind, id int32) error {
	selected := make(map[int32]bool)
	for _, row := range paths {
		if !selected[row.videoID] {
			if err := checkVideoStatusWritable(ctx, tx, row.videoID); err != nil {
				return err
			}
			selected[row.videoID] = true
		}
	}
	shared, err := r.sharedPaths(ctx, tx, selected)
	if err != nil {
		return err
	}
	assets, err := r.directoryAssets(ctx, tx, kind, id, paths, shared)
	if err != nil {
		return err
	}
	seenVideo := make(map[int32]bool)
	for _, row := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !seenVideo[row.videoID] {
			seenVideo[row.videoID] = true
			if err := r.updateVideoPath(ctx, tx, row, shared); err != nil {
				return err
			}
		}
		if row.pageID.Valid {
			if err := r.updatePagePath(ctx, tx, row, shared); err != nil {
				return err
			}
		}
	}
	return r.linkDirectoryAssets(ctx, assets)
}

func (r *sourceRelocation) sharedPaths(ctx context.Context, tx *sql.Tx, selected map[int32]bool) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT video_id,path,image FROM page WHERE path IS NOT NULL OR image IS NOT NULL
		UNION ALL SELECT id,path,NULL FROM video WHERE path<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	paths := make(map[string]bool)
	for rows.Next() {
		var id int32
		var path, image sql.NullString
		if err := rows.Scan(&id, &path, &image); err != nil {
			return nil, err
		}
		if !selected[id] {
			for _, item := range []sql.NullString{path, image} {
				if name, ok := mediaRelativePath(r.abs, item.String); item.Valid && ok {
					if _, under := pathUnder(r.old, name); under {
						paths[name] = true
					}
				}
			}
		}
	}
	return paths, rows.Err()
}

func (r *sourceRelocation) translate(name string) (string, string, error) {
	from, ok := mediaRelativePath(r.abs, name)
	if !ok {
		return "", "", ErrSourcePathConflict
	}
	rel, ok := pathUnder(r.old, from)
	if !ok {
		return "", "", ErrSourcePathConflict
	}
	return from, filepath.Join(r.destination, rel), nil
}

func (r *sourceRelocation) updateVideoPath(ctx context.Context, tx *sql.Tx, row sourceMediaPath, shared map[string]bool) error {
	if row.videoPath == "" {
		return nil
	}
	from, to, err := r.translate(row.videoPath)
	if err != nil {
		return err
	}
	info, err := optionalMediaEntry(r.root, from)
	if err != nil {
		return err
	}
	if info == nil {
		// No corresponding media has been published at this video path.
		return nil
	}
	switch {
	case info.IsDir():
		if err := r.ensureDirectory(to); err != nil {
			return err
		}
	case info.Mode().IsRegular():
		if err := r.linkPageFiles(from, to, shared); err != nil {
			return err
		}
	default:
		return ErrSourcePathConflict
	}
	if _, err := tx.ExecContext(ctx, "UPDATE video SET path=? WHERE id=?", to, row.videoID); err != nil {
		return err
	}
	r.changedVideos[row.videoID] = true
	return nil
}

func (r *sourceRelocation) updatePagePath(ctx context.Context, tx *sql.Tx, row sourceMediaPath, shared map[string]bool) error {
	pagePath, image := row.pagePath, row.image
	if pagePath.Valid && pagePath.String != "" {
		from, to, err := r.translate(pagePath.String)
		if err != nil {
			return err
		}
		if err := r.linkPageFiles(from, to, shared); err != nil {
			return err
		}
		pagePath.String = to
	}
	if image.Valid && image.String != "" && !strings.Contains(image.String, "://") && !strings.HasPrefix(image.String, "//") {
		if from, to, err := r.translate(image.String); err == nil {
			info, err := optionalMediaEntry(r.root, from)
			if err != nil {
				return err
			}
			if info != nil {
				if err := r.link(from, to, shared[from]); err != nil {
					return err
				}
				image.String = to
			}
		}
	}
	if pagePath == row.pagePath && image == row.image {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "UPDATE page SET path=?,image=? WHERE id=?", pagePath, image, row.pageID.Int64); err != nil {
		return err
	}
	r.changedVideos[row.videoID] = true
	return nil
}

func (r *sourceRelocation) linkPageFiles(from, to string, shared map[string]bool) error {
	if err := r.link(from, to, shared[from]); err != nil {
		return err
	}
	dir := filepath.Dir(from)
	stem := strings.TrimSuffix(filepath.Base(from), filepath.Ext(from))
	files, err := fs.ReadDir(r.root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return err
	}
	for _, entry := range files {
		name := entry.Name()
		if !entry.Type().IsRegular() || !isMediaSidecar(name, stem) {
			continue
		}
		source := filepath.Join(dir, name)
		if err := r.link(source, filepath.Join(filepath.Dir(to), name), shared[from] || shared[source]); err != nil {
			return err
		}
	}
	return nil
}

func isMediaSidecar(name, stem string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".srt", ".ass", ".vtt", ".nfo":
		return strings.HasPrefix(name, stem+".")
	case ".jpg", ".jpeg", ".png", ".webp":
		base := strings.TrimSuffix(name, filepath.Ext(name))
		return base == stem || base == stem+"-thumb" || base == stem+"-poster" || base == stem+"-fanart"
	default:
		return false
	}
}

func (r *sourceRelocation) ensureDirectory(dir string) error {
	for current := dir; current != "."; current = filepath.Dir(current) {
		info, err := optionalMediaEntry(r.root, current)
		if err != nil {
			return err
		}
		if info != nil && !info.IsDir() {
			return ErrSourcePathConflict
		}
	}
	return r.root.MkdirAll(dir, 0o750)
}

func (r *sourceRelocation) link(from, to string, retain bool) error {
	if existing := r.files[from]; existing != nil {
		existing.retain = existing.retain || retain
		return nil
	}
	if from == to {
		return nil
	}
	for parent := filepath.Dir(from); parent != "."; parent = filepath.Dir(parent) {
		info, err := r.root.Lstat(parent)
		if err != nil || !info.IsDir() {
			return ErrSourcePathConflict
		}
	}
	info, err := r.root.Lstat(from)
	if err != nil || !info.Mode().IsRegular() {
		return ErrSourcePathConflict
	}
	dir := filepath.Dir(to)
	if err := r.ensureDirectory(dir); err != nil {
		return err
	}
	created := false
	if err := r.root.Link(from, to); err == nil {
		created = true
	} else if errors.Is(err, fs.ErrExist) {
		before, err := r.root.Lstat(to)
		if err != nil || !os.SameFile(info, before) {
			return ErrSourcePathConflict
		}
	} else {
		return errors.Join(ErrSourcePathConflict, err)
	}
	r.files[from] = &relocatedFile{from: from, to: to, info: info, created: created, retain: retain}
	r.parents[dir] = true
	return nil
}

func (r *sourceRelocation) sync() error {
	for dir := range r.parents {
		for parent := dir; ; parent = filepath.Dir(parent) {
			f, err := r.root.Open(parent)
			if err != nil {
				return err
			}
			if err := errors.Join(f.Sync(), f.Close()); err != nil {
				return err
			}
			if parent == "." {
				break
			}
		}
	}
	return nil
}

func (r *sourceRelocation) rollback() {
	if r.keepLinks {
		return
	}
	for _, move := range r.files {
		if move.created {
			if info, err := r.root.Lstat(move.to); err == nil && os.SameFile(move.info, info) {
				_ = r.root.Remove(move.to)
			}
		}
	}
}

func (r *sourceRelocation) cleanup(clean bool) (moved, retained, cleaned int) {
	dirs := make(map[string]bool)
	destinations := make(map[string]bool, len(r.files))
	for _, move := range r.files {
		destinations[move.to] = true
	}
	for _, move := range r.files {
		old, errOld := r.root.Lstat(move.from)
		next, errNext := r.root.Lstat(move.to)
		if move.retain || destinations[move.from] || errOld != nil || errNext != nil ||
			!os.SameFile(move.info, old) || !os.SameFile(move.info, next) || r.root.Remove(move.from) != nil {
			retained++
			continue
		}
		moved++
		for dir := filepath.Dir(move.from); clean && dir != "."; dir = filepath.Dir(dir) {
			if _, ok := pathUnder(r.old, dir); !ok {
				break
			}
			dirs[dir] = true
			if dir == r.old {
				break
			}
		}
	}
	ordered := make([]string, 0, len(dirs))
	for dir := range dirs {
		ordered = append(ordered, dir)
	}
	slices.SortFunc(ordered, func(a, b string) int { return len(b) - len(a) })
	for _, dir := range ordered {
		if info, err := r.root.Lstat(dir); err == nil && info.IsDir() {
			if err := r.root.Remove(dir); err == nil {
				cleaned++
			}
		}
	}
	return moved, retained, cleaned
}
