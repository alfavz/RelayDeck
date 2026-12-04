//go:build windows

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"relaydeck/internal/adb"
	"relaydeck/internal/config"
	"relaydeck/internal/runner"
	"relaydeck/internal/server"
	"relaydeck/ui"
)

func main() {
	enableDPIAwareness()
	cfgPath, err := config.DefaultConfigPath()
	if err != nil {
		showError("RelayDeck Error", fmt.Sprintf("Gagal menentukan lokasi konfigurasi: %v", err))
		return
	}
	store, err := config.Open(cfgPath)
	if err != nil {
		showError("RelayDeck Error", fmt.Sprintf("Gagal membuka konfigurasi: %v", err))
		return
	}

	adbClient := adb.NewClient()
	mgr := runner.NewManager()

	srv, err := server.New(store, adbClient, mgr, ui.Files)
	if err != nil {
		showError("RelayDeck Error", fmt.Sprintf("Gagal memulai layanan lokal: %v", err))
		return
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		showError("RelayDeck Error", fmt.Sprintf("Gagal membuka port lokal: %v", err))
		return
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = httpSrv.Serve(ln)
	}()

	pollCtx, cancelPoll := context.WithCancel(context.Background())
	srv.StartPoller(pollCtx)

	defer func() {
		cancelPoll()
		_ = httpSrv.Close()
		mgr.Shutdown(srv.Tools(), store.Get().AutoStopGnirehtet)
	}()

	url := fmt.Sprintf("http://%s/", ln.Addr().String())
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "RelayDeck",
			Width:  1120,
			Height: 740,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		showError("RelayDeck", "Microsoft Edge WebView2 Runtime tidak ditemukan di Windows ini.")
		return
	}
	defer w.Destroy()
	w.SetSize(1120, 740, webview2.HintNone)
	wc := attachCustomWindow(w, store.Get().Theme != "light")
	srv.SetWindowController(wc)
	w.Navigate(url)
	w.Run()
}

func showError(title, msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	msgBox := user32.NewProc("MessageBoxW")
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(msg)
	_, _, _ = msgBox.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), 0x10)
}
