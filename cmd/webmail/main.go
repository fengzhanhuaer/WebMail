package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	webmail "webmail"
	"webmail/internal/api"
	"webmail/internal/applog"
	"webmail/internal/config"
	"webmail/internal/crypto"
	"webmail/internal/db"
	"webmail/internal/mail"
	"webmail/internal/oauth"
	"webmail/internal/updater"
	"webmail/internal/version"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-v":
			fmt.Printf("webmail %s (commit=%s buildTime=%s)\n", version.Version, version.Commit, version.BuildTime)
			return
		case "--build-time":
			fmt.Println(version.BuildTime)
			return
		}
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	applog.Init(cfg.DataDir)

	store, err := db.OpenWithShardLimit(cfg.DataDir, cfg.MaxMailDBMB*1024*1024)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	vault := crypto.NewVault(cfg.MasterKey)
	oauthMgr := oauth.NewManager(cfg, store, vault)
	remoteImgSvc := mail.NewRemoteImageService(store)
	defer remoteImgSvc.Stop()

	mailSvc := &mail.ClientService{
		Store:        store,
		Vault:        vault,
		OAuth:        oauthMgr,
		RemoteImages: remoteImgSvc,
	}
	syncer := mail.NewSyncer(mailSvc, time.Duration(cfg.SyncIntervalSeconds)*time.Second)
	syncer.Start()
	defer syncer.Stop()

	webFS, err := webmail.WebDistFS()
	if err != nil {
		log.Fatalf("load embedded web assets: %v", err)
	}

	var httpServer *http.Server
	upd := updater.NewManager(cfg.DataDir, func() {
		// Gracefully release listening socket and SQLite handles before syscall.Exec
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if httpServer != nil {
			_ = httpServer.Shutdown(ctx)
		}
		remoteImgSvc.Stop()
		syncer.Stop()
		_ = store.Close()
	})

	srv := &api.Server{
		Cfg:          cfg,
		Store:        store,
		Vault:        vault,
		OAuth:        oauthMgr,
		Mail:         mailSvc,
		Syncer:       syncer,
		RemoteImages: remoteImgSvc,
		Updater:      upd,
		WebFS:        webFS,
	}
	if err := srv.InitAuth(); err != nil {
		log.Fatalf("init auth credentials: %v", err)
	}

	httpServer = &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		pubInfo := cfg.PublicURL
		if pubInfo == "" {
			pubInfo = "auto (from reverse proxy / Host)"
		}
		applog.Info("system", fmt.Sprintf("WebMail %s 已启动", version.Version),
			fmt.Sprintf("commit=%s port=%s publicURL=%s dataDir=%s", version.Commit, cfg.Port, pubInfo, cfg.DataDir))
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down WebMail...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}
