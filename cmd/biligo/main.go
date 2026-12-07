package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"biligo/internal/applog"
	"biligo/internal/bilibili"
	"biligo/internal/config"
	"biligo/internal/database"
	"biligo/internal/downloader"
	"biligo/internal/media"
	"biligo/internal/network"
	"biligo/internal/notification"
	"biligo/internal/server"
	"biligo/internal/task"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "db" {
		if err := databaseCommand(os.Args[2:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
			slog.Error("database command failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("biligo stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logs := applog.NewBuffer(10000)
	logger := slog.New(logs.Capture(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
	slog.SetDefault(logger)

	path, err := filepath.Abs(cfg.DBPath)
	if err != nil {
		return err
	}
	if resolved, resolveErr := filepath.EvalSymlinks(path); resolveErr == nil {
		path = resolved
	} else if errors.Is(resolveErr, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return err
		}
		path = filepath.Join(parent, filepath.Base(path))
	} else {
		return resolveErr
	}
	cfg.DBPath = path
	lock, err := database.LockDatabase(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	previous, err := database.ApplyPendingRestore(context.Background(), path)
	if err != nil {
		return fmt.Errorf("apply pending database restore: %w", err)
	}
	if previous != "" {
		logger.Info("database restored", "previous_backup", previous)
	}

	db, err := database.Open(context.Background(), cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	initialized, err := db.InitializeEmptyDatabase(context.Background())
	if err != nil {
		return err
	}
	if initialized {
		logger.Info("initialized new biligo database with bootstrap config schema")
	}

	if err := db.InitializeTaskQueue(context.Background()); err != nil {
		return err
	}
	if err := db.InitializeCatalog(context.Background()); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workerContext, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	processor := media.New(media.Options{FFmpegPath: os.Getenv("BILIGO_FFMPEG_PATH"), FFprobePath: os.Getenv("BILIGO_FFPROBE_PATH")})
	transport := network.NewProxyTransport(db.NetworkProxy)
	defer transport.CloseIdleConnections()
	bili := bilibili.New(network.NewBiliRateTransport(transport, db.BiliRequestRate))
	mediaClient := task.MediaCDNClient()
	mediaClient.Transport = transport
	handlers := map[string]task.Handler{task.MergeDownloadedMedia: task.MergeHandler(cfg.MediaDir, processor),
		database.DeleteSourceTask:         task.SourceDeleteHandler(db, cfg.MediaDir),
		database.DeleteVideoTask:          task.VideoDeleteHandler(db, cfg.MediaDir),
		database.BackfillVideoSizesTask:   task.VideoSizeBackfillHandler(db, cfg.MediaDir),
		database.RefreshDanmakuTask:       task.DanmakuHandler(db, bili, cfg.MediaDir),
		database.SendScanNotificationTask: task.ScanNotificationHandler(db, notification.Sender{}),
		database.RefreshNFODatesTask:      task.RefreshNFODatesHandler(db, cfg.MediaDir),
		database.SyncBangumiTask:          task.BangumiSyncHandler(db, bili, cfg.BangumiAutoDownload),
		database.SyncPugvTask:             task.PugvSyncHandler(db, bili, cfg.PugvAutoDownload),
		database.SyncFavoriteTask:         task.SourceSyncHandler(db, bili, database.FavoriteKind, cfg.FavoriteAutoDownload),
		database.SyncSubmissionTask:       task.SourceSyncHandler(db, bili, database.SubmissionKind, cfg.SubmissionAutoDownload),
		database.SyncCollectionTask:       task.SourceSyncHandler(db, bili, database.CollectionKind, cfg.CollectionAutoDownload),
		database.SyncWatchLaterTask:       task.SourceSyncHandler(db, bili, database.WatchLaterKind, cfg.WatchLaterAutoDownload),
		database.DownloadFavoritePageTask: task.FavoriteDownloadHandler(db, bili,
			downloader.New(cfg.MediaDir, downloader.Options{Client: mediaClient}), processor, cfg.MediaDir),
	}
	for _, kind := range []string{database.SyncFavoriteTask, database.SyncWatchLaterTask,
		database.SyncCollectionTask, database.SyncSubmissionTask, database.SyncBangumiTask,
		database.SyncPugvTask, database.DownloadFavoritePageTask} {
		handlers[kind] = task.WithCredentialRefresh(db, bili, handlers[kind])
	}
	pageHandler := handlers[database.DownloadFavoritePageTask]
	delete(handlers, database.DownloadFavoritePageTask)
	worker := task.NewWorker(db, logger, handlers, task.Options{})
	downloadWorker := task.NewWorker(db, logger, map[string]task.Handler{database.DownloadFavoritePageTask: pageHandler},
		task.Options{Workers: database.MaxConcurrentVideos * database.MaxConcurrentPages})
	go func() {
		defer close(workerDone)
		var tasks sync.WaitGroup
		tasks.Go(func() { worker.Run(workerContext) })
		tasks.Go(func() { downloadWorker.Run(workerContext) })
		tasks.Go(func() {
			task.ScheduleSources(workerContext, db, logger, cfg.FavoriteScanInterval, cfg.ScanIntervalOverride)
		})
		tasks.Wait()
	}()

	defer func() {
		stopWorker()
		<-workerDone
	}()

	app := server.NewWithNetwork(cfg, db, logger, logs, transport, bili)
	httpServer := &http.Server{
		Addr:              cfg.Address,
		Handler:           app.Handler(),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("starting biligo", "address", cfg.Address, "database", cfg.DBPath, "media_dir", cfg.MediaDir)
		serverErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		_ = httpServer.Close()
		return err
	}
	return nil
}
