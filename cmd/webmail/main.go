package main

import (
	"context"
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
)

func main() {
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
	mailSvc := &mail.ClientService{
		Store: store,
		Vault: vault,
		OAuth: oauthMgr,
	}
	syncer := mail.NewSyncer(mailSvc, time.Duration(cfg.SyncIntervalSeconds)*time.Second)
	syncer.Start()
	defer syncer.Stop()

	webFS, err := webmail.WebDistFS()
	if err != nil {
		log.Fatalf("load embedded web assets: %v", err)
	}

	srv := &api.Server{
		Cfg:    cfg,
		Store:  store,
		Vault:  vault,
		OAuth:  oauthMgr,
		Mail:   mailSvc,
		Syncer: syncer,
		WebFS:  webFS,
	}
	if err := srv.InitAuth(); err != nil {
		log.Fatalf("init auth credentials: %v", err)
	}

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		pubInfo := cfg.PublicURL
		if pubInfo == "" {
			pubInfo = "auto (from reverse proxy / Host)"
		}
		applog.Info("system", "WebMail 服务已启动", "port="+cfg.Port+" publicURL="+pubInfo+" dataDir="+cfg.DataDir)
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
