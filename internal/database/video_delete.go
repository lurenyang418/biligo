package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const DeleteVideoTask = "biligo_delete_video"

var ErrVideoAlreadyDeleted = errors.New("视频已经被删除")

type DeleteVideoPayload struct {
	VideoID int32 `json:"video_id"`
}

func (db *DB) QueueVideoDeletion(ctx context.Context, id int32) (string, error) {
	if db.ReadOnly {
		return "", ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var deleted, hasPages bool
	if err := tx.QueryRowContext(ctx, `SELECT deleted,EXISTS(SELECT 1 FROM page WHERE video_id=video.id)
		FROM video WHERE id=?`, id).Scan(&deleted, &hasPages); err != nil {
		return "", err
	}
	if deleted && !hasPages {
		return "", ErrVideoAlreadyDeleted
	}
	payload, err := json.Marshal(DeleteVideoPayload{VideoID: id})
	if err != nil {
		return "", err
	}
	taskID, err := enqueueTask(ctx, tx, TaskSpec{Type: DeleteVideoTask, DedupeKey: strconv.Itoa(int(id)), Payload: payload, Priority: 1})
	if err != nil {
		return "", err
	}
	return taskID, tx.Commit()
}

// MarkVideoForDeletion makes the video unavailable before removing its files.
// Keep page records until cleanup completes so a retry can find remaining files.
func (db *DB) MarkVideoForDeletion(ctx context.Context, job Task, id int32) error {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return err
	}
	if err := checkVideoStatusWritable(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE video SET deleted=1 WHERE id=?", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET status='cancelled',cancel_requested=1,updated_at=CURRENT_TIMESTAMP
		WHERE status='pending' AND task_type IN (?,?) AND dedupe_key IN
		(SELECT CAST(id AS TEXT) FROM page WHERE video_id=?)`, DownloadFavoritePageTask, RefreshDanmakuTask, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET task_data=json_set(task_data,'$.marked',json('true'))
		WHERE public_id=? AND lease_token=?`, job.ID, job.Lease); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) FinishVideoDeletion(ctx context.Context, job Task, id int32, mediaDir string) (int, error) {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := fenceCatalogWrite(ctx, tx, job); err != nil {
		return 0, err
	}
	var deleted bool
	err = tx.QueryRowContext(ctx, "SELECT deleted FROM video WHERE id=?", id).Scan(&deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, tx.Commit()
	}
	if err != nil {
		return 0, err
	}
	if !deleted {
		return 0, ErrLeaseLost
	}

	rows, err := tx.QueryContext(ctx, "SELECT path,image FROM page WHERE video_id=?", id)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var candidates []deletePageFiles
	for rows.Next() {
		var page deletePageFiles
		if err := rows.Scan(&page.path, &page.image); err != nil {
			return 0, err
		}
		candidates = append(candidates, page)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	retained, err := removeVideoMedia(ctx, tx, map[int32]bool{id: true}, mediaDir, candidates)
	if err != nil {
		return retained, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM page WHERE video_id=?", id); err != nil {
		return retained, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE video SET path='',download_status=0,total_file_size_bytes=NULL WHERE id=?", id); err != nil {
		return retained, err
	}
	return retained, tx.Commit()
}

type deletePageFiles struct {
	path, image sql.NullString
}

func removeVideoMedia(ctx context.Context, tx *sql.Tx, selected map[int32]bool, dir string, pages []deletePageFiles) (int, error) {
	if len(pages) == 0 {
		return 0, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil || dir == "" {
		return 0, ErrSourcePath
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	inventory := newSourceRelocation(root, abs, ".", ".")
	shared, err := inventory.sharedPaths(ctx, tx, selected)
	if err != nil {
		return 0, err
	}
	targets := make(map[string]bool)
	retained := 0
	for _, page := range pages {
		if page.path.Valid && page.path.String != "" {
			name, ok := mediaRelativePath(abs, page.path.String)
			if !ok || !isRecordedMedia(name) {
				retained++
			} else {
				if err := addPageDeleteTargets(root, targets, name, shared[name]); err != nil {
					return retained, err
				}
			}
		}
		if page.image.Valid && page.image.String != "" && !strings.HasPrefix(page.image.String, "//") {
			if name, ok := mediaRelativePath(abs, page.image.String); ok && name != "." && isRecordedLocalArtwork(name) {
				targets[name] = targets[name] || shared[name]
			}
		}
	}
	otherStems := make(map[string][]string)
	for name := range shared {
		if isRecordedMedia(name) {
			dir := filepath.Dir(name)
			otherStems[dir] = append(otherStems[dir], strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
		}
	}
	for name, keep := range targets {
		if err := ctx.Err(); err != nil {
			return retained, err
		}
		info, err := optionalMediaEntry(root, name)
		if err != nil {
			return retained, err
		}
		if info == nil {
			continue
		}
		if keep || shared[name] || sharedMediaSidecar(name, otherStems) || !info.Mode().IsRegular() || !directoryChainIsPlain(root, filepath.Dir(name)) {
			retained++
			continue
		}
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return retained, err
		}
	}
	if err := removeEmptyMediaParents(ctx, tx, root, abs, selected, targets); err != nil {
		return retained, err
	}
	return retained, nil
}

func removeEmptyMediaParents(ctx context.Context, tx *sql.Tx, root *os.Root, abs string,
	selected map[int32]bool, targets map[string]bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT 0,path FROM favorite UNION ALL SELECT 0,path FROM collection
		UNION ALL SELECT 0,path FROM submission UNION ALL SELECT 0,path FROM watch_later
		UNION ALL SELECT 0,path FROM video_source UNION ALL SELECT id,path FROM video`)
	if err != nil {
		return err
	}
	protected := map[string]bool{".": true}
	for rows.Next() {
		var videoID int32
		var path string
		if err := rows.Scan(&videoID, &path); err != nil {
			rows.Close()
			return err
		}
		if videoID != 0 && selected[videoID] {
			continue
		}
		if name, ok := mediaRelativePath(abs, path); ok {
			for parent := name; parent != "."; parent = filepath.Dir(parent) {
				protected[parent] = true
			}
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	dirs := make(map[string]bool)
	for name := range targets {
		for parent := filepath.Dir(name); parent != "." && !protected[parent]; parent = filepath.Dir(parent) {
			dirs[parent] = true
		}
	}
	ordered := make([]string, 0, len(dirs))
	for dir := range dirs {
		ordered = append(ordered, dir)
	}
	slices.SortFunc(ordered, func(a, b string) int { return len(b) - len(a) })
	for _, dir := range ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if directoryChainIsPlain(root, dir) {
			// Remove only succeeds on an empty directory. Other files and
			// concurrent writers keep the directory in place.
			_ = root.Remove(dir)
		}
	}
	return nil
}

func addPageDeleteTargets(root *os.Root, targets map[string]bool, name string, shared bool) error {
	targets[name] = targets[name] || shared
	dir := filepath.Dir(name)
	if !directoryChainIsPlain(root, dir) {
		return nil
	}
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	stem := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	for _, entry := range entries {
		if entry.Type().IsRegular() && isMediaSidecar(entry.Name(), stem) {
			sidecar := filepath.Join(dir, entry.Name())
			targets[sidecar] = targets[sidecar] || shared
		}
	}
	return nil
}

func sharedMediaSidecar(name string, stems map[string][]string) bool {
	for _, stem := range stems[filepath.Dir(name)] {
		if isMediaSidecar(filepath.Base(name), stem) {
			return true
		}
	}
	return false
}

func isRecordedMedia(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v", ".webm", ".mkv", ".mov", ".avi", ".wmv", ".flv", ".ts", ".m4s",
		".strm", ".m4a", ".aac", ".mp3", ".flac", ".wav", ".ogg", ".opus":
		return true
	}
	return false
}

func isRecordedLocalArtwork(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

func directoryChainIsPlain(root *os.Root, dir string) bool {
	for parent := dir; parent != "."; parent = filepath.Dir(parent) {
		info, err := root.Lstat(parent)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}
