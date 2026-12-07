package database

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var ErrSourcePath = errors.New("视频源路径必须位于媒体目录内")
var ErrSourcePathConflict = errors.New("已有文件无法安全移动，请检查源路径、目标冲突和文件系统")

type SourcePathReset struct {
	OldPath  string `json:"old_path"`
	NewPath  string `json:"new_path"`
	Moved    int    `json:"moved_files_count"`
	Videos   int    `json:"updated_videos_count"`
	Cleaned  int    `json:"cleaned_folders_count"`
	Retained int    `json:"retained_files_count,omitempty"`
}

type sourceMediaPath struct {
	videoID         int32
	videoPath       string
	pageID          sql.NullInt64
	pagePath, image sql.NullString
}

func sourceVideoScope(kind ScanSourceKind) string {
	if kind.EpisodeType() != 0 {
		return "video.source_id=? AND video.source_type=" + strconv.Itoa(kind.EpisodeType())
	}
	return "video." + kind.videoKey() + "=?"
}

func (db *DB) ResetSourcePath(ctx context.Context, kind ScanSourceKind, id int32, mediaDir, destination string, move, clean bool) (SourcePathReset, error) {
	var result SourcePathReset
	if db.ReadOnly {
		return result, ErrCatalogReadOnly
	}
	if !kind.Supported() {
		return result, sql.ErrNoRows
	}
	abs, err := filepath.Abs(mediaDir)
	if err != nil || mediaDir == "" {
		return result, ErrSourcePath
	}
	newPath, ok := mediaRelativePath(abs, destination)
	if !ok {
		return result, ErrSourcePath
	}
	result.NewPath = newPath
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	where := " WHERE id=?" + kind.sourceScope()
	if err := tx.QueryRowContext(ctx, "SELECT path FROM "+kind.table()+where, id).Scan(&result.OldPath); err != nil {
		return result, err
	}
	if !move {
		_, err := tx.ExecContext(ctx, "UPDATE "+kind.table()+" SET path=?"+where, newPath, id)
		if err != nil {
			return result, err
		}
		return result, tx.Commit()
	}
	old, ok := mediaRelativePath(abs, result.OldPath)
	if !ok {
		return result, ErrSourcePath
	}
	if old == newPath {
		return result, tx.Commit()
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return result, err
	}
	defer root.Close()
	paths, err := listSourceMediaPaths(ctx, tx, kind, id)
	if err != nil {
		return result, err
	}
	relocation := newSourceRelocation(root, abs, old, newPath)
	defer relocation.rollback()
	if err := relocation.apply(ctx, tx, paths, kind, id); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE "+kind.table()+" SET path=?"+where, newPath, id); err != nil {
		return result, err
	}
	if err := relocation.sync(); err != nil {
		return result, err
	}
	// If SQLite reports an error while committing, the outcome may not be
	// known yet. Leave both copies and let a later retry reconcile them.
	relocation.keepLinks = true
	if err := tx.Commit(); err != nil {
		return result, err
	}
	result.Videos = len(relocation.changedVideos)
	result.Moved, result.Retained, result.Cleaned = relocation.cleanup(clean)
	return result, nil
}

func listSourceMediaPaths(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32) ([]sourceMediaPath, error) {
	rows, err := tx.QueryContext(ctx, `SELECT video.id,video.path,page.id,page.path,page.image
		FROM video LEFT JOIN page ON page.video_id=video.id WHERE `+sourceVideoScope(kind)+` ORDER BY video.id,page.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []sourceMediaPath
	for rows.Next() {
		var path sourceMediaPath
		if err := rows.Scan(&path.videoID, &path.videoPath, &path.pageID, &path.pagePath, &path.image); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

func mediaRelativePath(root, name string) (string, bool) {
	if name == "" || strings.Contains(name, "://") || strings.ContainsRune(name, 0) {
		return "", false
	}
	if filepath.IsAbs(name) {
		relative, err := filepath.Rel(root, name)
		return relative, err == nil && filepath.IsLocal(relative)
	}
	return filepath.Clean(name), filepath.IsLocal(name)
}

func pathUnder(base, name string) (string, bool) {
	rel, err := filepath.Rel(base, name)
	return rel, err == nil && filepath.IsLocal(rel)
}

func optionalMediaEntry(root *os.Root, name string) (fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return info, err
}
