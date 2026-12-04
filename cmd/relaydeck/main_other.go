//go:build !windows

package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"relaydeck/internal/adb"
	"relaydeck/internal/config"
	"relaydeck/internal/runner"
	"relaydeck/internal/server"
	"relaydeck/ui"
)

func main() {
	cfgPath, err := config.DefaultConfigPath()
	if err != nil {
		log.Fatalf("gagal menentukan lokasi konfigurasi: %v", err)
	}
	store, err := config.Open(cfgPath)
	if err != nil {
		log.Fatalf("gagal membuka konfigurasi: %v", err)
	}

	adbClient := adb.NewClient()
	mgr := runner.NewManager()

	srv, err := server.New(store, adbClient, mgr, ui.Files)
	if err != nil {
		log.Fatalf("gagal inisialisasi server lokal: %v", err)
	}

	addr := os.Getenv("RELAYDECK_ADDR")
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("gagal listen port lokal: %v", err)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("http serve error: %v", err)
		}
	}()

	pollCtx, cancelPoll := context.WithCancel(context.Background())
	srv.StartPoller(pollCtx)

	url := fmt.Sprintf("http://%s/", ln.Addr().String())
	fmt.Printf("RelayDeck berjalan di %s\nTekan Ctrl+C untuk berhenti.\n", url)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	cancelPoll()
	_ = httpSrv.Close()
	mgr.Shutdown(srv.Tools(), store.Get().AutoStopGnirehtet)
}
