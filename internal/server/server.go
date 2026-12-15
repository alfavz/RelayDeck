package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"relaydeck/internal/adb"
	"relaydeck/internal/clipboard"
	"relaydeck/internal/config"
	"relaydeck/internal/runner"
)

// WindowController handles native frameless window operations on desktop.
type WindowController interface {
	Minimize()
	ToggleMaximize()
	Close()
	StartDrag()
	SetTheme(dark bool)
}

// Server exposes RelayDeck embedded UI and local HTTP APIs for WebView2.
type Server struct {
	store     *config.Store
	adbClient *adb.Client
	mgr       *runner.Manager
	uiFS      fs.FS
	winCtrl   WindowController

	mu             sync.RWMutex
	tools          adb.ToolPaths
	devices        []adb.Device
	selectedSerial string
	telemetry      *adb.Telemetry
	lastPollErr    string
	dlProgress     adb.DownloadProgress

	pollGate sync.Mutex
}

// StatePayload is returned by GET /api/state.
type StatePayload struct {
	Tools          adb.ToolPaths  `json:"tools"`
	Devices        []adb.Device   `json:"devices"`
	SelectedSerial string         `json:"selectedSerial"`
	Telemetry      *adb.Telemetry `json:"telemetry"`
	LastPollErr    string         `json:"lastPollErr"`
	Process        runner.Status      `json:"process"`
	Config         config.Config      `json:"config"`
	Display        adb.DisplayProfile `json:"display"`
}

// New constructs a Server and runs initial tool discovery.
func New(store *config.Store, adbClient *adb.Client, mgr *runner.Manager, embeddedUI embed.FS) (*Server, error) {
	sub, err := fs.Sub(embeddedUI, ".")
	if err != nil {
		return nil, err
	}
	cfg := store.Get()
	tools := adb.DiscoverTools(cfg.ToolsDir)
	s := &Server{
		store:     store,
		adbClient: adbClient,
		mgr:       mgr,
		uiFS:      sub,
		tools:     tools,
	}
	if tools.Dir != "" {
		mgr.LogApp("Folder tools terdeteksi: " + tools.Dir)
	} else {
		mgr.LogApp("Folder scrcpy/adb belum terdeteksi otomatis; atur manual di tab Pengaturan")
	}
	return s, nil
}

// SetWindowController attaches native desktop window controls.
func (s *Server) SetWindowController(wc WindowController) {
	s.mu.Lock()
	s.winCtrl = wc
	s.mu.Unlock()
}

// StartPoller starts the periodic 3-second device/telemetry monitor until ctx cancels.
func (s *Server) StartPoller(ctx context.Context) {
	if tools := s.Tools(); tools.ADB != "" {
		bootCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		_ = s.adbClient.StartServer(bootCtx, tools.ADB)
		cancel()
	}
	s.pollOnce()
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.pollOnce()
			}
		}
	}()
}

// Tools returns the latest discovered ToolPaths.
func (s *Server) Tools() adb.ToolPaths {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tools
}

func (s *Server) pollOnce() {
	if !s.pollGate.TryLock() {
		return
	}
	defer s.pollGate.Unlock()

	tools := s.Tools()
	if tools.ADB == "" {
		s.mu.Lock()
		s.devices = nil
		s.telemetry = nil
		s.lastPollErr = ""
		s.mu.Unlock()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	devs, err := s.adbClient.Devices(ctx, tools.ADB)
	if err != nil {
		_ = s.adbClient.StartServer(ctx, tools.ADB)
		devs, err = s.adbClient.Devices(ctx, tools.ADB)
	}
	if err != nil {
		s.mu.Lock()
		prevErr := s.lastPollErr
		s.devices = nil
		s.telemetry = nil
		s.lastPollErr = err.Error()
		s.mu.Unlock()
		if prevErr != err.Error() {
			s.mgr.LogApp("ADB error: " + err.Error())
		}
		return
	}

	s.mu.RLock()
	currentSerial := s.selectedSerial
	s.mu.RUnlock()

	chosen := chooseSerial(devs, currentSerial)
	var telPtr *adb.Telemetry
	for _, d := range devs {
		if d.Serial == chosen && d.State == "device" {
			tCtx, tCancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
			if t, err := s.adbClient.Telemetry(tCtx, tools.ADB, chosen); err == nil {
				telPtr = &t
			}
			tCancel()
			break
		}
	}

	s.mu.Lock()
	s.devices = devs
	s.selectedSerial = chosen
	s.telemetry = telPtr
	s.lastPollErr = ""
	s.mu.Unlock()
}

func chooseSerial(devs []adb.Device, current string) string {
	if len(devs) == 0 {
		return ""
	}
	if current != "" {
		for _, d := range devs {
			if d.Serial == current {
				return current
			}
		}
	}
	for _, d := range devs {
		if d.State == "device" {
			return d.Serial
		}
	}
	return devs[0].Serial
}

// Handler returns the HTTP router for UI assets and local APIs.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/device/select", s.handleSelectDevice)
	mux.HandleFunc("/api/logs", s.handleLogs)
	mux.HandleFunc("/api/logs/clear", s.handleClearLogs)
	mux.HandleFunc("/api/scrcpy/start", s.handleScrcpyStart)
	mux.HandleFunc("/api/scrcpy/stop", s.handleScrcpyStop)
	mux.HandleFunc("/api/scrcpy/record/start", s.handleRecordStart)
	mux.HandleFunc("/api/scrcpy/record/stop", s.handleRecordStop)
	mux.HandleFunc("/api/apps", s.handleListApps)
	mux.HandleFunc("/api/gnirehtet/start", s.handleGnirehtetStart)
	mux.HandleFunc("/api/gnirehtet/stop", s.handleGnirehtetStop)
	mux.HandleFunc("/api/gnirehtet/install", s.handleGnirehtetInstall)
	mux.HandleFunc("/api/device/screenshot", s.handleScreenshot)
	mux.HandleFunc("/api/device/action", s.handleDeviceAction)
	mux.HandleFunc("/api/files", s.handleListFiles)
	mux.HandleFunc("/api/files/push", s.handlePushFiles)
	mux.HandleFunc("/api/files/pull", s.handlePullFile)
	mux.HandleFunc("/api/files/delete", s.handleDeleteFile)
	mux.HandleFunc("/api/files/install-apk", s.handleInstallAPK)
	mux.HandleFunc("/api/bridge/open-url", s.handleOpenURL)
	mux.HandleFunc("/api/bridge/type-text", s.handleTypeText)
	mux.HandleFunc("/api/notes", s.handleNotes)
	mux.HandleFunc("/api/notes/", s.handleDeleteNote)
	mux.HandleFunc("/api/clipboard/copy", s.handleCopyClipboard)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/settings/redetect", s.handleRedetect)
	mux.HandleFunc("/api/tools/download", s.handleToolsDownload)
	mux.HandleFunc("/api/tools/progress", s.handleToolsProgress)
	mux.HandleFunc("/api/adb/restart", s.handleADBRestart)
	mux.HandleFunc("/api/adb/pair", s.handleADBPair)
	mux.HandleFunc("/api/window/minimize", s.handleWindowAction("minimize"))
	mux.HandleFunc("/api/window/maximize", s.handleWindowAction("maximize"))
	mux.HandleFunc("/api/window/close", s.handleWindowAction("close"))
	mux.HandleFunc("/api/window/drag", s.handleWindowAction("drag"))

	fileSrv := http.FileServer(http.FS(s.uiFS))
	mux.Handle("/", fileSrv)
	return mux
}

func (s *Server) activeReadySerial(requested string) (string, error) {
	s.mu.RLock()
	devs := append([]adb.Device(nil), s.devices...)
	sel := s.selectedSerial
	s.mu.RUnlock()

	target := strings.TrimSpace(requested)
	if target == "" {
		target = sel
	}
	if target == "" {
		return "", errors.New("belum ada HP terhubung; colok kabel USB dengan Debugging USB aktif")
	}
	for _, d := range devs {
		if d.Serial == target {
			switch d.State {
			case "device":
				return d.Serial, nil
			case "unauthorized":
				return "", errors.New("izin USB Debugging belum diterima; lihat layar HP dan tekan Izinkan")
			default:
				return "", fmt.Errorf("perangkat dalam status %s; coba cabut-colok kabel USB", d.State)
			}
		}
	}
	return target, nil
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	s.mu.RLock()
	payload := StatePayload{
		Tools:          s.tools,
		Devices:        append([]adb.Device(nil), s.devices...),
		SelectedSerial: s.selectedSerial,
		Telemetry:      s.telemetry,
		LastPollErr:    s.lastPollErr,
		Process:        s.mgr.Status(),
		Config:         s.store.Get(),
		Display:        adb.DetectDisplay(),
	}
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleSelectDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Serial string `json:"serial"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	s.selectedSerial = strings.TrimSpace(req.Serial)
	s.mu.Unlock()
	s.pollOnce()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.Logs())
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Target string `json:"target"`
	}
	_ = readJSON(r, &req)
	s.mgr.ClearLogs(req.Target)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleScrcpyStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Preset string                     `json:"preset"`
		Custom *config.CustomPresetConfig `json:"custom"`
		Serial string                     `json:"serial"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	serial, err := s.activeReadySerial(req.Serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	preset := req.Preset
	if preset == "" {
		preset = s.store.Get().ActivePreset
	}
	cfg, err := s.store.Update(func(c *config.Config) {
		c.ActivePreset = preset
		if req.Custom != nil {
			c.CustomPreset = *req.Custom
		}
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.mgr.StartScrcpy(s.Tools(), cfg.ActivePreset, cfg.CustomPreset, serial); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "preset": cfg.ActivePreset})
}

func (s *Server) handleScrcpyStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	s.mgr.StopScrcpy()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRecordStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
		return
	}
	serial, err := s.activeReadySerial("")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	recDir := filepath.Join(s.store.Get().PullDir, "Recordings")
	outPath, err := s.mgr.StartRecording(s.Tools(), serial, recDir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": outPath})
}

func (s *Server) handleRecordStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
		return
	}
	s.mgr.StopRecording()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
		return
	}
	serial, err := s.activeReadySerial(r.URL.Query().Get("serial"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	apps, err := s.adbClient.ListApps(ctx, s.Tools().Scrcpy, serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func (s *Server) handleGnirehtetStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	if _, err := s.activeReadySerial(""); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mgr.StartGnirehtet(s.Tools()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGnirehtetStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	s.mgr.StopGnirehtet(s.Tools())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGnirehtetInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	tools := s.Tools()
	if tools.GnirehtetAPK == "" {
		writeError(w, http.StatusBadRequest, "file gnirehtet.apk belum ditemukan di folder tools")
		return
	}
	serial, err := s.activeReadySerial("")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	msg, err := s.adbClient.InstallAPK(ctx, tools.ADB, serial, tools.GnirehtetAPK, true)
	if err != nil {
		s.mgr.LogApp("Install gnirehtet.apk gagal: " + err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mgr.LogApp("gnirehtet.apk terpasang ke " + serial)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleScreenshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	tools := s.Tools()
	serial, err := s.activeReadySerial("")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	pngBytes, err := s.adbClient.ScreenshotPNG(ctx, tools.ADB, serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	shotsDir := filepath.Join(s.store.Get().PullDir, "Screenshots")
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	outPath := filepath.Join(shotsDir, "Screenshot_"+time.Now().Format("20060102_150405")+".png")
	if err := os.WriteFile(outPath, pngBytes, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	clipErr := clipboard.SetPNG(pngBytes)
	copied := clipErr == nil
	s.mgr.LogApp("Screenshot tersimpan: " + outPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"path":      outPath,
		"clipboard": copied,
	})
}

func (s *Server) handleDeviceAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Action string `json:"action"`
		Serial string `json:"serial"`
		Addr   string `json:"addr"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	tools := s.Tools()
	cfg := s.store.Get()

	switch req.Action {
	case "open-pull-dir":
		if err := adb.OpenFolderSelect(cfg.PullDir); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	case "open-tools-dir":
		if tools.Dir == "" {
			writeError(w, http.StatusBadRequest, "folder tools belum ditemukan")
			return
		}
		if err := adb.OpenFolderSelect(tools.Dir); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	case "connect-wireless":
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		out, err := s.adbClient.ConnectWireless(ctx, tools.ADB, req.Addr)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.mgr.LogApp("Wireless ADB: " + out)
		s.pollOnce()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": out})
		return
	}

	serial, err := s.activeReadySerial(req.Serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	keyMap := map[string]int{
		"wake":     224,
		"sleep":    223,
		"power":    26,
		"vol-up":   24,
		"vol-down": 25,
		"home":     3,
		"back":     4,
	}
	if code, ok := keyMap[req.Action]; ok {
		if err := s.adbClient.KeyEvent(ctx, tools.ADB, serial, code); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	if req.Action == "tcpip" {
		addr, err := s.adbClient.EnableWirelessADB(ctx, tools.ADB, serial)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		msg := "Mode ADB Wi-Fi (port 5555) aktif"
		if addr != "" {
			msg = "ADB Wi-Fi aktif di " + addr + " (cabut kabel lalu tekan Hubungkan)"
		}
		s.mgr.LogApp(msg)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "addr": addr, "message": msg})
		return
	}

	writeError(w, http.StatusBadRequest, "aksi perangkat tidak dikenal")
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	serial, err := s.activeReadySerial(r.URL.Query().Get("serial"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	dir, entries, err := s.adbClient.ListFiles(ctx, s.Tools().ADB, serial, r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    dir,
		"entries": entries,
	})
}

func (s *Server) handlePushFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	serial, err := s.activeReadySerial(r.URL.Query().Get("serial"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	targetDir := r.URL.Query().Get("dir")
	if targetDir == "" {
		targetDir = "/sdcard/Download"
	}

	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "payload upload tidak valid")
		return
	}

	var uploaded []string
	tools := s.Tools()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if part.FileName() == "" {
			_ = part.Close()
			continue
		}

		tmpPath, err := copyPartToTemp(part)
		_ = part.Close()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		remotePath, pushErr := s.adbClient.PushFile(ctx, tools.ADB, serial, tmpPath, targetDir, part.FileName())
		cancel()
		_ = os.Remove(tmpPath)
		if pushErr != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("gagal kirim %s: %v", part.FileName(), pushErr))
			return
		}
		uploaded = append(uploaded, remotePath)
		s.mgr.LogApp("Terkirim ke HP: " + remotePath)
	}
	if len(uploaded) == 0 {
		writeError(w, http.StatusBadRequest, "tidak ada file yang dipilih")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paths": uploaded})
}

func (s *Server) handlePullFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		RemotePath string `json:"remotePath"`
		Serial     string `json:"serial"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	serial, err := s.activeReadySerial(req.Serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	destPath, err := s.adbClient.PullFile(ctx, s.Tools().ADB, serial, req.RemotePath, s.store.Get().PullDir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mgr.LogApp("Ditarik ke laptop: " + destPath)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "localPath": destPath})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		RemotePath string `json:"remotePath"`
		Serial     string `json:"serial"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	serial, err := s.activeReadySerial(req.Serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.adbClient.DeleteFile(ctx, s.Tools().ADB, serial, req.RemotePath); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mgr.LogApp("Dihapus dari HP: " + req.RemotePath)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleInstallAPK(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	serial, err := s.activeReadySerial(r.URL.Query().Get("serial"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "payload upload APK tidak valid")
		return
	}

	var results []string
	tools := s.Tools()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if part.FileName() == "" {
			_ = part.Close()
			continue
		}
		tmpPath, err := copyPartToTemp(part)
		_ = part.Close()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		res, instErr := s.adbClient.InstallAPK(ctx, tools.ADB, serial, tmpPath, false)
		cancel()
		_ = os.Remove(tmpPath)
		if instErr != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("gagal install %s: %v", part.FileName(), instErr))
			return
		}
		results = append(results, part.FileName()+": "+res)
		s.mgr.LogApp("APK terpasang: " + part.FileName())
	}
	if len(results) == 0 {
		writeError(w, http.StatusBadRequest, "tidak ada file APK yang dipilih")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}

func copyPartToTemp(part io.Reader) (string, error) {
	tmp, err := os.CreateTemp("", "relaydeck-upload-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, part); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func (s *Server) handleOpenURL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		URL      string `json:"url"`
		Serial   string `json:"serial"`
		SaveNote bool   `json:"saveNote"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	serial, err := s.activeReadySerial(req.Serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := s.adbClient.OpenURL(ctx, s.Tools().ADB, serial, req.URL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.SaveNote {
		_, _, _ = s.store.AddQuickNote(strings.TrimSpace(req.URL), "url")
	}
	s.mgr.LogApp("Link dibuka di HP: " + strings.TrimSpace(req.URL))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTypeText(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Text     string `json:"text"`
		Serial   string `json:"serial"`
		SaveNote bool   `json:"saveNote"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	serial, err := s.activeReadySerial(req.Serial)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.adbClient.TypeText(ctx, s.Tools().ADB, serial, req.Text); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.SaveNote {
		_, _, _ = s.store.AddQuickNote(strings.TrimSpace(req.Text), "text")
	}
	s.mgr.LogApp("Teks diketik ke HP")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleNotes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Text string `json:"text"`
		Kind string `json:"kind"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	clean := strings.TrimSpace(req.Text)
	if clean == "" {
		writeError(w, http.StatusBadRequest, "catatan kosong")
		return
	}
	note, cfg, err := s.store.AddQuickNote(clean, req.Kind)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"note": note, "quickNotes": cfg.QuickNotes})
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/notes/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id catatan kosong")
		return
	}
	cfg, err := s.store.DeleteQuickNote(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quickNotes": cfg.QuickNotes})
}

func (s *Server) handleCopyClipboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := clipboard.SetText(req.Text); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	var req struct {
		ToolsDir          *string                    `json:"toolsDir"`
		PullDir           *string                    `json:"pullDir"`
		Theme             *string                    `json:"theme"`
		AutoStopGnirehtet *bool                      `json:"autoStopGnirehtet"`
		CustomPreset      *config.CustomPresetConfig `json:"customPreset"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.store.Update(func(c *config.Config) {
		if req.ToolsDir != nil {
			c.ToolsDir = strings.TrimSpace(*req.ToolsDir)
		}
		if req.PullDir != nil {
			c.PullDir = strings.TrimSpace(*req.PullDir)
		}
		if req.Theme != nil {
			c.Theme = *req.Theme
		}
		if req.AutoStopGnirehtet != nil {
			c.AutoStopGnirehtet = *req.AutoStopGnirehtet
		}
		if req.CustomPreset != nil {
			c.CustomPreset = *req.CustomPreset
		}
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tools := adb.DiscoverTools(cfg.ToolsDir)
	s.mu.Lock()
	s.tools = tools
	s.mu.Unlock()
	s.pollOnce()
	if req.Theme != nil {
		s.mu.RLock()
		wc := s.winCtrl
		s.mu.RUnlock()
		if wc != nil {
			wc.SetTheme(*req.Theme != "light")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": cfg, "tools": tools})
}

func (s *Server) handleRedetect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	tools := adb.DiscoverTools(s.store.Get().ToolsDir)
	s.mu.Lock()
	s.tools = tools
	s.mu.Unlock()
	if tools.ADB != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		_ = s.adbClient.StartServer(ctx, tools.ADB)
		cancel()
	}
	s.pollOnce()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tools": tools})
}

func (s *Server) handleToolsDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
		return
	}
	s.mu.Lock()
	if s.dlProgress.Active {
		prog := s.dlProgress
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "progress": prog})
		return
	}
	s.dlProgress = adb.DownloadProgress{Active: true, Step: "Starting download...", Percent: 1}
	s.mu.Unlock()

	destDir := s.store.Get().ToolsDir
	if destDir == "" {
		destDir = adb.DefaultToolsInstallDir()
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		defer cancel()

		tools, err := adb.DownloadOfficialTools(ctx, destDir, s.mgr.LogApp, func(p adb.DownloadProgress) {
			s.mu.Lock()
			s.dlProgress = p
			s.mu.Unlock()
		})
		if err != nil {
			s.mgr.LogApp("Tools download failed: " + err.Error())
			s.mu.Lock()
			s.dlProgress = adb.DownloadProgress{Active: false, Error: err.Error(), Step: err.Error()}
			s.mu.Unlock()
			return
		}

		_, _ = s.store.Update(func(c *config.Config) {
			c.ToolsDir = destDir
		})
		s.mu.Lock()
		s.tools = tools
		s.dlProgress = adb.DownloadProgress{Active: false, Step: "Official tools downloaded and ready", Percent: 100, Done: true}
		s.mu.Unlock()
		if tools.ADB != "" {
			_ = s.adbClient.StartServer(ctx, tools.ADB)
		}
		s.pollOnce()
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": true})
}

func (s *Server) handleToolsProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
		return
	}
	s.mu.RLock()
	prog := s.dlProgress
	tools := s.tools
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"progress": prog, "tools": tools})
}

func (s *Server) handleADBPair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
		return
	}
	tools := s.Tools()
	if tools.ADB == "" {
		writeError(w, http.StatusBadRequest, "adb.exe not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	raw, devs, err := s.adbClient.PairProbe(ctx, tools.ADB)
	if err != nil {
		s.mgr.LogApp("ADB pair scan error: " + err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if raw != "" {
		s.mgr.LogApp("adb devices: " + strings.ReplaceAll(raw, "\n", " | "))
	}
	s.pollOnce()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": devs, "raw": raw})
}

func (s *Server) handleADBRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
		return
	}
	tools := s.Tools()
	if tools.ADB == "" {
		writeError(w, http.StatusBadRequest, "adb.exe belum ditemukan")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	s.adbClient.KillServer(ctx, tools.ADB)
	time.Sleep(250 * time.Millisecond)
	if err := s.adbClient.StartServer(ctx, tools.ADB); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("gagal memulai ulang adb: %v", err))
		return
	}
	s.mgr.LogApp("Server ADB dimulai ulang")
	s.pollOnce()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleWindowAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "metode tidak didukung")
			return
		}
		s.mu.RLock()
		wc := s.winCtrl
		s.mu.RUnlock()
		if wc != nil {
			switch action {
			case "minimize":
				wc.Minimize()
			case "maximize":
				wc.ToggleMaximize()
			case "close":
				wc.Close()
			case "drag":
				wc.StartDrag()
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
