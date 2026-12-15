package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ToolPaths describes discovered binaries needed by RelayDeck.
type ToolPaths struct {
	Dir             string   `json:"dir"`
	ADB             string   `json:"adb"`
	Scrcpy          string   `json:"scrcpy"`
	Gnirehtet       string   `json:"gnirehtet"`
	GnirehtetAPK    string   `json:"gnirehtetApk"`
	HasADB          bool     `json:"hasAdb"`
	HasScrcpy       bool     `json:"hasScrcpy"`
	HasGnirehtet    bool     `json:"hasGnirehtet"`
	HasGnirehtetAPK bool     `json:"hasGnirehtetApk"`
	Candidates      []string `json:"candidates"`
}

// Device represents an attached Android device reported by adb devices -l.
type Device struct {
	Serial      string `json:"serial"`
	State       string `json:"state"`
	Model       string `json:"model"`
	Product     string `json:"product"`
	TransportID string `json:"transportId"`
}

// Telemetry holds live battery, thermal, storage, and identity readings from a phone.
type Telemetry struct {
	Serial         string  `json:"serial"`
	MarketName     string  `json:"marketName"`
	AndroidVersion string  `json:"androidVersion"`
	Level          int     `json:"level"`
	TempC          float64 `json:"tempC"`
	TempStatus     string  `json:"tempStatus"`     // "adem", "hangat", "panas"
	ChargingState  string  `json:"chargingState"`  // "charging", "discharging", "paused", "full"
	Plugged        string  `json:"plugged"`        // "usb", "ac", "wireless", "none"
	StorageTotal   int64   `json:"storageTotal"`   // bytes
	StorageUsed    int64   `json:"storageUsed"`    // bytes
	StorageAvail   int64   `json:"storageAvail"`   // bytes
	StorageUsedPct int     `json:"storageUsedPct"` // 0..100
	UpdatedAt      string  `json:"updatedAt"`
}

// FileEntry represents a directory entry on Android shared storage.
type FileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
}

type cachedIdentity struct {
	marketName     string
	androidVersion string
}

// Client wraps ADB operations for device telemetry, file transfer, and quick actions.
type Client struct {
	mu    sync.Mutex
	ident map[string]cachedIdentity
}

// NewClient constructs a new ADB Client.
func NewClient() *Client {
	return &Client{
		ident: make(map[string]cachedIdentity),
	}
}

func exeName(base string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(base), ".exe") {
		return base + ".exe"
	}
	return base
}

// DiscoverTools locates adb, scrcpy, gnirehtet, and gnirehtet.apk across candidate locations.
func DiscoverTools(configuredDir string) ToolPaths {
	var searchDirs []string
	seen := make(map[string]struct{})
	addDir := func(d string) {
		if d == "" {
			return
		}
		clean := filepath.Clean(d)
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[key] = struct{}{}
			searchDirs = append(searchDirs, clean)
		}
	}

	addDir(configuredDir)
	if exe, err := os.Executable(); err == nil {
		addDir(filepath.Dir(exe))
		addDir(filepath.Join(filepath.Dir(exe), "tools"))
	}
	if cwd, err := os.Getwd(); err == nil {
		addDir(cwd)
		addDir(filepath.Join(cwd, "tools"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		addDir(filepath.Join(home, "Downloads", "RelayDeck", "tools"))
		dl := filepath.Join(home, "Downloads")
		if entries, err := os.ReadDir(dl); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				nameLower := strings.ToLower(ent.Name())
				if strings.Contains(nameLower, "scrcpy") || strings.Contains(nameLower, "gnirehtet") || strings.Contains(nameLower, "platform-tools") {
					p1 := filepath.Join(dl, ent.Name())
					addDir(p1)
					if sub, err := os.ReadDir(p1); err == nil {
						for _, s := range sub {
							if s.IsDir() {
								addDir(filepath.Join(p1, s.Name()))
							}
						}
					}
				}
			}
		}
	}

	var candidates []string
	for _, d := range searchDirs {
		if hasAnyTool(d) {
			candidates = append(candidates, d)
		}
	}

	findIn := func(filename string) string {
		for _, d := range searchDirs {
			cand := filepath.Join(d, filename)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
		if !strings.HasSuffix(strings.ToLower(filename), ".apk") {
			if lp, err := exec.LookPath(filename); err == nil {
				return lp
			}
		}
		return ""
	}

	out := ToolPaths{
		ADB:          findIn(exeName("adb")),
		Scrcpy:       findIn(exeName("scrcpy")),
		Gnirehtet:    findIn(exeName("gnirehtet")),
		GnirehtetAPK: findIn("gnirehtet.apk"),
		Candidates:   candidates,
	}
	out.HasADB = out.ADB != ""
	out.HasScrcpy = out.Scrcpy != ""
	out.HasGnirehtet = out.Gnirehtet != ""
	out.HasGnirehtetAPK = out.GnirehtetAPK != ""

	switch {
	case out.Scrcpy != "":
		out.Dir = filepath.Dir(out.Scrcpy)
	case out.ADB != "":
		out.Dir = filepath.Dir(out.ADB)
	case configuredDir != "":
		out.Dir = filepath.Clean(configuredDir)
	case len(candidates) > 0:
		out.Dir = candidates[0]
	}

	// If gnirehtet wasn't in the primary folder, check other candidate dirs too.
	if out.Gnirehtet == "" || out.GnirehtetAPK == "" {
		for _, d := range candidates {
			if out.Gnirehtet == "" {
				p := filepath.Join(d, exeName("gnirehtet"))
				if st, err := os.Stat(p); err == nil && !st.IsDir() {
					out.Gnirehtet = p
					out.HasGnirehtet = true
				}
			}
			if out.GnirehtetAPK == "" {
				p := filepath.Join(d, "gnirehtet.apk")
				if st, err := os.Stat(p); err == nil && !st.IsDir() {
					out.GnirehtetAPK = p
					out.HasGnirehtetAPK = true
				}
			}
		}
	}

	return out
}

func hasAnyTool(dir string) bool {
	for _, f := range []string{exeName("adb"), exeName("scrcpy"), exeName("gnirehtet")} {
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func (c *Client) runADB(ctx context.Context, adbPath, serial string, args ...string) (string, error) {
	if adbPath == "" {
		return "", errors.New("adb.exe belum ditemukan")
	}
	full := make([]string, 0, len(args)+2)
	if serial != "" {
		full = append(full, "-s", serial)
	}
	full = append(full, args...)
	cmd := CommandHidden(ctx, adbPath, full...)
	cmd.Dir = filepath.Dir(adbPath)
	// Prevent spawned adb.exe fork-server from holding stdout/stderr pipes open after exit.
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	combined := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
	if err != nil {
		if combined != "" {
			return stdout.String(), fmt.Errorf("%v: %s", err, combined)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

// StartServer starts the background ADB daemon without inheriting Go pipe handles.
func (c *Client) StartServer(ctx context.Context, adbPath string) error {
	if adbPath == "" {
		return errors.New("adb.exe belum ditemukan")
	}
	cmd := CommandHidden(ctx, adbPath, "start-server")
	cmd.Dir = filepath.Dir(adbPath)
	cmd.WaitDelay = 500 * time.Millisecond
	return cmd.Run()
}

// PairProbe runs `adb reconnect offline` + `adb devices -l` to prompt USB debugging authorization on attached phones.
func (c *Client) PairProbe(ctx context.Context, adbPath string) (string, []Device, error) {
	if adbPath == "" {
		return "", nil, errors.New("adb.exe not found")
	}
	_ = c.StartServer(ctx, adbPath)
	_, _ = c.runADB(ctx, adbPath, "", "reconnect", "offline")
	out, err := c.runADB(ctx, adbPath, "", "devices", "-l")
	if err != nil {
		return out, nil, err
	}
	return strings.TrimSpace(out), ParseDevices(out), nil
}

// KillServer stops the running ADB daemon so locks on the tools folder are released.
func (c *Client) KillServer(ctx context.Context, adbPath string) {
	if adbPath != "" {
		cmd := CommandHidden(ctx, adbPath, "kill-server")
		cmd.Dir = filepath.Dir(adbPath)
		cmd.WaitDelay = 500 * time.Millisecond
		_ = cmd.Run()
		KillImageWindows(filepath.Base(adbPath))
		return
	}
	KillImageWindows("adb.exe")
}

// Devices lists attached devices using adb devices -l.
func (c *Client) Devices(ctx context.Context, adbPath string) ([]Device, error) {
	if adbPath == "" {
		return nil, errors.New("adb.exe belum ditemukan")
	}
	out, err := c.runADB(ctx, adbPath, "", "devices", "-l")
	if err != nil {
		return nil, err
	}
	return ParseDevices(out), nil
}

// ParseDevices parses stdout from `adb devices -l`.
func ParseDevices(out string) []Device {
	var list []Device
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "*") || strings.HasPrefix(strings.ToLower(line), "list of devices") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		dev := Device{
			Serial: fields[0],
			State:  fields[1],
		}
		for _, tok := range fields[2:] {
			if k, v, ok := strings.Cut(tok, ":"); ok {
				switch k {
				case "model":
					dev.Model = strings.ReplaceAll(v, "_", " ")
				case "product":
					dev.Product = v
				case "transport_id":
					dev.TransportID = v
				}
			}
		}
		list = append(list, dev)
	}
	return list
}

// Telemetry queries live battery, thermal, storage, and cached model info from serial.
func (c *Client) Telemetry(ctx context.Context, adbPath, serial string) (Telemetry, error) {
	if serial == "" {
		return Telemetry{}, errors.New("perangkat belum dipilih")
	}
	t := Telemetry{
		Serial:    serial,
		TempStatus: "adem",
		UpdatedAt: time.Now().Format("15:04:05"),
	}

	id := c.getIdentity(ctx, adbPath, serial)
	t.MarketName = id.marketName
	t.AndroidVersion = id.androidVersion

	if batOut, err := c.runADB(ctx, adbPath, serial, "shell", "dumpsys", "battery"); err == nil {
		b := ParseBattery(batOut)
		t.Level = b.Level
		t.TempC = b.TempC
		t.TempStatus = b.TempStatus
		t.ChargingState = b.ChargingState
		t.Plugged = b.Plugged
	} else {
		return Telemetry{}, err
	}

	if dfOut, err := c.runADB(ctx, adbPath, serial, "shell", "df", "-k", "/sdcard"); err == nil {
		st := ParseStorageDF(dfOut)
		t.StorageTotal = st.TotalBytes
		t.StorageUsed = st.UsedBytes
		t.StorageAvail = st.AvailBytes
		t.StorageUsedPct = st.UsedPct
	}
	return t, nil
}

func (c *Client) getIdentity(ctx context.Context, adbPath, serial string) cachedIdentity {
	c.mu.Lock()
	cached, ok := c.ident[serial]
	c.mu.Unlock()
	if ok && cached.marketName != "" {
		return cached
	}

	market, _ := c.runADB(ctx, adbPath, serial, "shell", "getprop", "ro.product.marketname")
	market = strings.TrimSpace(market)
	if market == "" {
		model, _ := c.runADB(ctx, adbPath, serial, "shell", "getprop", "ro.product.model")
		market = strings.TrimSpace(model)
	}
	if market == "" {
		market = serial
	}
	ver, _ := c.runADB(ctx, adbPath, serial, "shell", "getprop", "ro.build.version.release")
	ver = strings.TrimSpace(ver)

	id := cachedIdentity{marketName: market, androidVersion: ver}
	c.mu.Lock()
	c.ident[serial] = id
	c.mu.Unlock()
	return id
}

// BatteryReading represents parsed fields from `dumpsys battery`.
type BatteryReading struct {
	Level         int
	TempC         float64
	TempStatus    string
	ChargingState string
	Plugged       string
}

// ParseBattery extracts battery level, temperature, plug source, and charging state.
func ParseBattery(out string) BatteryReading {
	r := BatteryReading{
		TempStatus:    "adem",
		ChargingState: "discharging",
		Plugged:       "none",
	}
	var ac, usb, wireless bool
	var statusCode int
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "AC powered":
			ac = strings.EqualFold(v, "true")
		case "USB powered":
			usb = strings.EqualFold(v, "true")
		case "Wireless powered":
			wireless = strings.EqualFold(v, "true")
		case "status":
			statusCode, _ = strconv.Atoi(v)
		case "level":
			r.Level, _ = strconv.Atoi(v)
		case "temperature":
			if tenths, err := strconv.Atoi(v); err == nil {
				r.TempC = float64(tenths) / 10.0
			}
		}
	}

	switch {
	case ac:
		r.Plugged = "ac"
	case usb:
		r.Plugged = "usb"
	case wireless:
		r.Plugged = "wireless"
	}

	switch statusCode {
	case 2:
		r.ChargingState = "charging"
	case 3:
		r.ChargingState = "discharging"
	case 4:
		r.ChargingState = "paused"
	case 5:
		r.ChargingState = "full"
	default:
		if r.Plugged != "none" {
			r.ChargingState = "charging"
		}
	}

	switch {
	case r.TempC >= 40.5:
		r.TempStatus = "panas"
	case r.TempC >= 36.0:
		r.TempStatus = "hangat"
	default:
		r.TempStatus = "adem"
	}
	return r
}

// StorageReading stores parsed storage byte values.
type StorageReading struct {
	TotalBytes int64
	UsedBytes  int64
	AvailBytes int64
	UsedPct    int
}

// ParseStorageDF parses output of `df -k /sdcard`.
func ParseStorageDF(out string) StorageReading {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	var tokens []string
	for i := 1; i < len(lines); i++ {
		f := strings.Fields(lines[i])
		if len(f) == 0 {
			continue
		}
		tokens = append(tokens, f...)
	}
	// Standard POSIX df -k columns: Filesystem 1K-blocks Used Available Use% Mounted-on
	for i := 0; i+4 < len(tokens); i++ {
		totalKB, err1 := strconv.ParseInt(tokens[i+1], 10, 64)
		usedKB, err2 := strconv.ParseInt(tokens[i+2], 10, 64)
		availKB, err3 := strconv.ParseInt(tokens[i+3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || totalKB <= 0 {
			continue
		}
		pctStr := strings.TrimSuffix(tokens[i+4], "%")
		pct, _ := strconv.Atoi(pctStr)
		if pct == 0 && totalKB > 0 {
			pct = int((usedKB * 100) / totalKB)
		}
		return StorageReading{
			TotalBytes: totalKB * 1024,
			UsedBytes:  usedKB * 1024,
			AvailBytes: availKB * 1024,
			UsedPct:    pct,
		}
	}
	return StorageReading{}
}

// SanitizeRemotePath restricts paths safely to Android shared storage (/sdcard or /storage/emulated/0).
func SanitizeRemotePath(p string) (string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if trimmed == "" || trimmed == "/" {
		return "/sdcard", nil
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", errors.New("path tidak valid (tidak boleh mengandung ..)")
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "/sdcard" || strings.HasPrefix(cleaned, "/sdcard/") ||
		cleaned == "/storage/emulated/0" || strings.HasPrefix(cleaned, "/storage/emulated/0/") {
		return cleaned, nil
	}
	return "", errors.New("hanya folder penyimpanan bersama (/sdcard) yang diizinkan")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ListFiles lists directory contents inside /sdcard on the connected phone.
func (c *Client) ListFiles(ctx context.Context, adbPath, serial, remoteDir string) (string, []FileEntry, error) {
	safeDir, err := SanitizeRemotePath(remoteDir)
	if err != nil {
		return "", nil, err
	}
	// Trailing slash resolves /sdcard symlink on Android toybox.
	cmdStr := fmt.Sprintf("ls -la %s/", shellQuote(safeDir))
	out, err := c.runADB(ctx, adbPath, serial, "shell", cmdStr)
	if err != nil {
		return safeDir, nil, err
	}
	entries := ParseLS(safeDir, out)
	return safeDir, entries, nil
}

var lsLineRe = regexp.MustCompile(`^([dlcbps-])\S+\s+\d+\s+\S+\s+\S+\s+(\d+)\s+(\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2})\s+(.+)$`)

// ParseLS parses Android toybox `ls -la` output into sorted FileEntry slice.
func ParseLS(parentDir, out string) []FileEntry {
	var list []FileEntry
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "total ") {
			continue
		}
		m := lsLineRe.FindStringSubmatch(line)
		if len(m) != 5 {
			continue
		}
		ftype, sizeStr, modTime, name := m[1], m[2], m[3], m[4]
		if ftype == "l" {
			if targetIdx := strings.Index(name, " -> "); targetIdx > 0 {
				name = name[:targetIdx]
			}
		}
		name = strings.TrimSpace(name)
		if name == "." || name == ".." || name == "" {
			continue
		}
		sz, _ := strconv.ParseInt(sizeStr, 10, 64)
		isDir := ftype == "d"
		list = append(list, FileEntry{
			Name:    name,
			Path:    path.Join(parentDir, name),
			IsDir:   isDir,
			Size:    sz,
			ModTime: modTime,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsDir != list[j].IsDir {
			return list[i].IsDir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list
}

// PushFile uploads a local file onto Android shared storage via adb push.
func (c *Client) PushFile(ctx context.Context, adbPath, serial, localPath, remoteDir, filename string) (string, error) {
	safeDir, err := SanitizeRemotePath(remoteDir)
	if err != nil {
		return "", err
	}
	base := filepath.Base(strings.TrimSpace(filename))
	if base == "" || base == "." || base == ".." {
		base = filepath.Base(localPath)
	}
	remotePath := path.Join(safeDir, base)
	_, err = c.runADB(ctx, adbPath, serial, "push", localPath, remotePath)
	if err != nil {
		return "", err
	}
	// Notify Android MediaStore when transferring media or documents so gallery picks it up immediately.
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".mp4", ".mkv", ".mp3", ".m4a", ".flac", ".pdf", ".cbz":
		_, _ = c.runADB(ctx, adbPath, serial, "shell", "am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d "+shellQuote("file://"+remotePath))
	}
	return remotePath, nil
}

// PullFile downloads remotePath from Android into localDestDir, avoiding overwriting existing files.
func (c *Client) PullFile(ctx context.Context, adbPath, serial, remotePath, localDestDir string) (string, error) {
	safeRemote, err := SanitizeRemotePath(remotePath)
	if err != nil {
		return "", err
	}
	if safeRemote == "/sdcard" || safeRemote == "/storage/emulated/0" {
		return "", errors.New("pilih file atau subfolder spesifik untuk ditarik")
	}
	if err := os.MkdirAll(localDestDir, 0o755); err != nil {
		return "", err
	}
	base := filepath.Base(safeRemote)
	destPath := uniqueLocalPath(localDestDir, base)
	if _, err := c.runADB(ctx, adbPath, serial, "pull", safeRemote, destPath); err != nil {
		return "", err
	}
	return destPath, nil
}

func uniqueLocalPath(dir, name string) string {
	cand := filepath.Join(dir, name)
	if _, err := os.Stat(cand); errors.Is(err, os.ErrNotExist) {
		return cand
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i <= 999; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(next); errors.Is(err, os.ErrNotExist) {
			return next
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, time.Now().Unix(), ext))
}

// DeleteFile deletes a file or subfolder inside Android shared storage (never /sdcard root).
func (c *Client) DeleteFile(ctx context.Context, adbPath, serial, remotePath string) error {
	safeRemote, err := SanitizeRemotePath(remotePath)
	if err != nil {
		return err
	}
	if safeRemote == "/sdcard" || safeRemote == "/storage/emulated/0" {
		return errors.New("tidak boleh menghapus root penyimpanan")
	}
	_, err = c.runADB(ctx, adbPath, serial, "shell", "rm -rf "+shellQuote(safeRemote))
	return err
}

// InstallAPK installs an APK via adb install -r, automatically retrying with low-SDK bypass when Android 14+ rejects old targetSdk.
func (c *Client) InstallAPK(ctx context.Context, adbPath, serial, apkPath string, forceBypass bool) (string, error) {
	if _, err := os.Stat(apkPath); err != nil {
		return "", fmt.Errorf("file APK tidak ditemukan: %w", err)
	}
	args := []string{"install", "-r"}
	if forceBypass {
		args = append(args, "--bypass-low-target-sdk-block")
	}
	args = append(args, apkPath)
	out, err := c.runADB(ctx, adbPath, serial, args...)
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	msg := err.Error()
	if !forceBypass && (strings.Contains(msg, "INSTALL_FAILED_DEPRECATED_SDK_VERSION") || strings.Contains(msg, "low-target-sdk")) {
		out2, err2 := c.runADB(ctx, adbPath, serial, "install", "-r", "--bypass-low-target-sdk-block", apkPath)
		if err2 == nil {
			return strings.TrimSpace(out2) + " (bypass targetSdk lama)", nil
		}
		return "", err2
	}
	return "", err
}

// ScreenshotPNG captures the phone screen cleanly via `adb exec-out screencap -p`.
func (c *Client) ScreenshotPNG(ctx context.Context, adbPath, serial string) ([]byte, error) {
	if adbPath == "" {
		return nil, errors.New("adb.exe belum ditemukan")
	}
	if serial == "" {
		return nil, errors.New("perangkat belum dipilih")
	}
	cmd := CommandHidden(ctx, adbPath, "-s", serial, "exec-out", "screencap", "-p")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("gagal mengambil screenshot: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	data := stdout.Bytes()
	if !bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4e, 0x47}) {
		return nil, errors.New("output screenshot tidak valid (pastikan layar HP tidak terkunci DRM)")
	}
	return data, nil
}

// OpenURL opens a validated http/https URL in the phone's default browser.
func (c *Client) OpenURL(ctx context.Context, adbPath, serial, rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("URL kosong")
	}
	if !strings.HasPrefix(strings.ToLower(trimmed), "http://") && !strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		trimmed = "https://" + trimmed
	}
	parsed, err := url.ParseRequestURI(trimmed)
	if err != nil || parsed.Host == "" {
		return errors.New("format URL tidak valid")
	}
	cmdStr := "am start -a android.intent.action.VIEW -d " + shellQuote(parsed.String())
	_, err = c.runADB(ctx, adbPath, serial, "shell", cmdStr)
	return err
}

// TypeText sends ASCII text directly to the active input field on the phone via adb shell input text.
func (c *Client) TypeText(ctx context.Context, adbPath, serial, text string) error {
	if text == "" {
		return errors.New("teks kosong")
	}
	var b strings.Builder
	for _, r := range text {
		switch r {
		case ' ':
			b.WriteString("%s")
		case '\n', '\r':
			b.WriteString("%s")
		case '&', '|', ';', '<', '>', '(', ')', '$', '`', '"', '\'', '\\', '*', '?', '~', '#', '!':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			if r >= 32 && r <= 126 {
				b.WriteRune(r)
			}
		}
	}
	encoded := b.String()
	if encoded == "" {
		return errors.New("teks tidak mengandung karakter ASCII yang bisa diketik ADB")
	}
	_, err := c.runADB(ctx, adbPath, serial, "shell", "input text "+shellQuote(encoded))
	return err
}

// KeyEvent triggers an Android key event code.
func (c *Client) KeyEvent(ctx context.Context, adbPath, serial string, keyCode int) error {
	_, err := c.runADB(ctx, adbPath, serial, "shell", "input", "keyevent", strconv.Itoa(keyCode))
	return err
}

// ParseWiFiIP extracts wlan0/device IPv4 source address from `adb shell ip route`.
func ParseWiFiIP(out string) string {
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if !strings.Contains(raw, "wlan") && !strings.Contains(raw, "src ") {
			continue
		}
		fields := strings.Fields(raw)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "src" && strings.Count(fields[i+1], ".") == 3 {
				return fields[i+1]
			}
		}
	}
	return ""
}

// EnableWirelessADB opens TCP/IP port 5555 on the USB-connected device and returns the detected Wi-Fi address if available.
func (c *Client) EnableWirelessADB(ctx context.Context, adbPath, serial string) (string, error) {
	ipOut, _ := c.runADB(ctx, adbPath, serial, "shell", "ip", "route")
	ip := ParseWiFiIP(ipOut)
	if _, err := c.runADB(ctx, adbPath, serial, "tcpip", "5555"); err != nil {
		return "", err
	}
	if ip != "" {
		return ip + ":5555", nil
	}
	return "", nil
}

// ConnectWireless connects ADB over TCP/IP to addr (e.g. 192.168.1.12:5555).
func (c *Client) ConnectWireless(ctx context.Context, adbPath, addr string) (string, error) {
	clean := strings.TrimSpace(addr)
	if clean == "" {
		return "", errors.New("alamat IP:port kosong")
	}
	if !strings.Contains(clean, ":") {
		clean += ":5555"
	}
	out, err := c.runADB(ctx, adbPath, "", "connect", clean)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// AppEntry represents an installed Android app reported by `scrcpy --list-apps`.
type AppEntry struct {
	Name    string `json:"name"`
	Package string `json:"package"`
}

// ListApps queries installed launchable apps via `scrcpy --list-apps`.
func (c *Client) ListApps(ctx context.Context, scrcpyPath, serial string) ([]AppEntry, error) {
	if scrcpyPath == "" {
		return nil, errors.New("scrcpy.exe not found")
	}
	args := []string{"--list-apps"}
	if serial != "" {
		args = append([]string{"-s", serial}, args...)
	}
	cmd := CommandHidden(ctx, scrcpyPath, args...)
	cmd.Dir = filepath.Dir(scrcpyPath)
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("failed to list apps: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	return ParseScrcpyApps(stdout.String()), nil
}

// ParseScrcpyApps parses `scrcpy --list-apps` output lines (` * App Name   com.pkg`).
func ParseScrcpyApps(out string) []AppEntry {
	var apps []AppEntry
	for _, raw := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "* ") && !strings.HasPrefix(line, "- ") {
			continue
		}
		body := strings.TrimSpace(line[2:])
		lastSpace := strings.LastIndexAny(body, " \t")
		if lastSpace <= 0 {
			continue
		}
		name := strings.TrimSpace(body[:lastSpace])
		pkg := strings.TrimSpace(body[lastSpace+1:])
		if name != "" && strings.Contains(pkg, ".") {
			apps = append(apps, AppEntry{Name: name, Package: pkg})
		}
	}
	sort.Slice(apps, func(i, j int) bool {
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})
	return apps
}
