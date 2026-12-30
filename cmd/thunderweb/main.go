package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	thunderweb "thunderweb"
	"thunderweb/internal/api"
	"thunderweb/internal/config"
	"thunderweb/internal/crypto"
	"thunderweb/internal/db"
	"thunderweb/internal/mail"
	"thunderweb/internal/oauth"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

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

	webFS, err := thunderweb.WebDistFS()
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
		log.Printf("ThunderWeb listening on http://0.0.0.0:%s (Public URL: %s, DataDir: %s)", cfg.Port, cfg.PublicURL, cfg.DataDir)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down ThunderWeb...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}
