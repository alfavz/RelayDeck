package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"relaydeck/internal/adb"
	"relaydeck/internal/config"
)

const maxLogEntries = 300

// LogEntry holds a single timestamped line for a service stream.
type LogEntry struct {
	Time string `json:"time"`
	Line string `json:"line"`
}

// LogsSnapshot returns buffered logs for scrcpy, gnirehtet, and nodus app events.
type LogsSnapshot struct {
	Scrcpy    []LogEntry `json:"scrcpy"`
	Gnirehtet []LogEntry `json:"gnirehtet"`
	App       []LogEntry `json:"app"`
}

// Status reports live running state for managed subprocesses.
type Status struct {
	ScrcpyRunning    bool   `json:"scrcpyRunning"`
	ScrcpyPreset     string `json:"scrcpyPreset"`
	GnirehtetRunning bool   `json:"gnirehtetRunning"`
	RecordingRunning bool   `json:"recordingRunning"`
}

type logRing struct {
	mu      sync.Mutex
	entries []LogEntry
}

func (r *logRing) add(line string) {
	trimmed := strings.TrimRight(line, "\r\n")
	if trimmed == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, LogEntry{
		Time: time.Now().Format("15:04:05"),
		Line: trimmed,
	})
	if len(r.entries) > maxLogEntries {
		r.entries = append([]LogEntry(nil), r.entries[len(r.entries)-maxLogEntries:]...)
	}
}

func (r *logRing) list() []LogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]LogEntry, len(r.entries))
	copy(out, r.entries)
	return out
}

func (r *logRing) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = nil
}

// Manager safely supervises scrcpy and gnirehtet subprocesses with zero console windows.
type Manager struct {
	mu sync.Mutex

	scrcpyCmd    *exec.Cmd
	scrcpyDone   chan struct{}
	scrcpyPreset string

	recordCmd  *exec.Cmd
	recordDone chan struct{}

	gnirehtetCmd  *exec.Cmd
	gnirehtetDone chan struct{}

	scrcpyLogs    logRing
	gnirehtetLogs logRing
	appLogs       logRing
}

// NewManager creates a process Manager.
func NewManager() *Manager {
	return &Manager{}
}

// LogApp appends a structured internal RelayDeck event line.
func (m *Manager) LogApp(msg string) {
	m.appLogs.add(msg)
}

// Status returns current running flags for scrcpy and gnirehtet.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{
		ScrcpyRunning:    m.scrcpyCmd != nil,
		ScrcpyPreset:     m.scrcpyPreset,
		GnirehtetRunning: m.gnirehtetCmd != nil,
		RecordingRunning: m.recordCmd != nil,
	}
}

// Logs returns copies of buffered service logs.
func (m *Manager) Logs() LogsSnapshot {
	return LogsSnapshot{
		Scrcpy:    m.scrcpyLogs.list(),
		Gnirehtet: m.gnirehtetLogs.list(),
		App:       m.appLogs.list(),
	}
}

// ClearLogs empties one ("scrcpy", "gnirehtet", "app") or all ("all") log buffers.
func (m *Manager) ClearLogs(target string) {
	switch target {
	case "scrcpy":
		m.scrcpyLogs.clear()
	case "gnirehtet":
		m.gnirehtetLogs.clear()
	case "app":
		m.appLogs.clear()
	default:
		m.scrcpyLogs.clear()
		m.gnirehtetLogs.clear()
		m.appLogs.clear()
	}
}

// BuildScrcpyArgs constructs scrcpy CLI flags for a preset without leaking empty/invalid values.
func BuildScrcpyArgs(preset string, custom config.CustomPresetConfig, serial string) []string {
	var args []string
	if serial != "" {
		args = append(args, "-s", serial)
	}
	switch preset {
	case "adem":
		args = append(args, "-S", "-w", "--max-fps=20", "-m", "1080", "-b", "2M", "--no-audio")
	case "seimbang":
		args = append(args, "-S", "-w", "--max-fps=30", "-m", "1280", "-b", "4M")
	case "normal":
		// Full resolution, default 60fps, audio enabled, screen active.
	case "gaming":
		args = append(args, "-S", "-w", "-b", "8M", "--max-fps=60")
	case "desktop":
		spec := adb.DetectDisplay().NewDisplaySpec
		args = append(args, "-w", "--new-display="+spec, "-f", "--no-vd-destroy-content")
	case "custom":
		if custom.NewDisplay != "" {
			args = append(args, "--new-display="+custom.NewDisplay)
		}
		if custom.KeepVDContent {
			args = append(args, "--no-vd-destroy-content")
		}
		if custom.Fullscreen {
			args = append(args, "-f")
		}
		if custom.ScreenOff {
			args = append(args, "-S")
		}
		if custom.StayAwake {
			args = append(args, "-w")
		}
		if custom.MaxFPS > 0 {
			args = append(args, fmt.Sprintf("--max-fps=%d", custom.MaxFPS))
		}
		if custom.MaxSize > 0 {
			args = append(args, "-m", fmt.Sprintf("%d", custom.MaxSize))
		}
		if custom.BitrateMbps > 0 {
			args = append(args, "-b", fmt.Sprintf("%dM", custom.BitrateMbps))
		}
		if custom.NoAudio {
			args = append(args, "--no-audio")
		} else if custom.AudioSource != "" {
			args = append(args, "--audio-source="+custom.AudioSource)
		}
		if custom.VideoCodec != "" {
			args = append(args, "--video-codec="+custom.VideoCodec)
		}
		if custom.GamepadUHID {
			args = append(args, "--gamepad=uhid")
		}
		if custom.StartApp != "" {
			args = append(args, "--start-app="+custom.StartApp)
		}
	}
	return args
}

// StartScrcpy starts scrcpy with the chosen preset; if already running, restarts ONLY scrcpy without touching adb or gnirehtet.
func (m *Manager) StartScrcpy(tools adb.ToolPaths, preset string, custom config.CustomPresetConfig, serial string) error {
	if tools.Scrcpy == "" {
		return errors.New("scrcpy.exe belum ditemukan; atur Folder Tools di tab Pengaturan")
	}

	m.stopScrcpyInternal()

	args := BuildScrcpyArgs(preset, custom, serial)
	cmd := adb.CommandGUI(context.Background(), tools.Scrcpy, args...)
	cmd.Dir = filepath.Dir(tools.Scrcpy)
	cmd.Env = toolEnv(tools)

	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("gagal menjalankan scrcpy: %w", err)
	}

	done := make(chan struct{})
	m.mu.Lock()
	m.scrcpyCmd = cmd
	m.scrcpyDone = done
	m.scrcpyPreset = preset
	m.mu.Unlock()

	m.scrcpyLogs.add(fmt.Sprintf("scrcpy mulai [%s]: scrcpy %s", preset, strings.Join(args, " ")))
	m.appLogs.add(fmt.Sprintf("Mirror scrcpy aktif (preset: %s)", preset))

	go pipeLines(stdout, m.scrcpyLogs.add)
	go pipeLines(stderr, m.scrcpyLogs.add)
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		if m.scrcpyCmd == cmd {
			m.scrcpyCmd = nil
			m.scrcpyDone = nil
		}
		m.mu.Unlock()
		if err != nil {
			m.scrcpyLogs.add(fmt.Sprintf("scrcpy berhenti: %v", err))
		} else {
			m.scrcpyLogs.add("scrcpy ditutup.")
		}
		close(done)
	}()
	return nil
}

// StopScrcpy terminates the managed scrcpy window if running.
func (m *Manager) StopScrcpy() {
	m.stopScrcpyInternal()
	m.appLogs.add("Mirror scrcpy dihentikan.")
}

func (m *Manager) stopScrcpyInternal() {
	m.mu.Lock()
	cmd := m.scrcpyCmd
	done := m.scrcpyDone
	m.mu.Unlock()

	if cmd == nil {
		return
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

// StartGnirehtet clears any lingering gnirehtet instance (preventing port 31416 error 10048) and runs `gnirehtet run` hidden.
func (m *Manager) StartGnirehtet(tools adb.ToolPaths) error {
	if tools.Gnirehtet == "" {
		return errors.New("gnirehtet.exe belum ditemukan; ekstrak bareng ke folder scrcpy atau atur Folder Tools")
	}

	m.mu.Lock()
	alreadyRunning := m.gnirehtetCmd != nil
	m.mu.Unlock()
	if alreadyRunning {
		return nil
	}

	// Ensure no orphan gnirehtet holds TCP port 31416 (fixes os error 10048).
	adb.KillImageWindows(filepath.Base(tools.Gnirehtet))
	time.Sleep(150 * time.Millisecond)

	cmd := adb.CommandHidden(context.Background(), tools.Gnirehtet, "run")
	cmd.Dir = filepath.Dir(tools.Gnirehtet)
	cmd.Env = toolEnv(tools)

	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("gagal menjalankan gnirehtet: %w", err)
	}

	done := make(chan struct{})
	m.mu.Lock()
	m.gnirehtetCmd = cmd
	m.gnirehtetDone = done
	m.mu.Unlock()

	m.gnirehtetLogs.add("gnirehtet run dimulai di background (tanpa terminal)")
	m.appLogs.add("Internet USB (gnirehtet) dinyalakan")

	go pipeLines(stdout, m.gnirehtetLogs.add)
	go pipeLines(stderr, m.gnirehtetLogs.add)
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		if m.gnirehtetCmd == cmd {
			m.gnirehtetCmd = nil
			m.gnirehtetDone = nil
		}
		m.mu.Unlock()
		if err != nil {
			m.gnirehtetLogs.add(fmt.Sprintf("gnirehtet berhenti: %v", err))
		} else {
			m.gnirehtetLogs.add("gnirehtet berhenti.")
		}
		close(done)
	}()
	return nil
}

// StopGnirehtet stops the gnirehtet client on phone and terminates the desktop relay cleanly.
func (m *Manager) StopGnirehtet(tools adb.ToolPaths) {
	if tools.Gnirehtet != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		stopCmd := adb.CommandHidden(ctx, tools.Gnirehtet, "stop")
		stopCmd.Dir = filepath.Dir(tools.Gnirehtet)
		stopCmd.Env = toolEnv(tools)
		_ = stopCmd.Run()
		cancel()
	}

	m.mu.Lock()
	cmd := m.gnirehtetCmd
	done := m.gnirehtetDone
	m.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
	}
	if tools.Gnirehtet != "" {
		adb.KillImageWindows(filepath.Base(tools.Gnirehtet))
	} else {
		adb.KillImageWindows("gnirehtet.exe")
	}
	m.appLogs.add("Internet USB (gnirehtet) dimatikan")
}

// StartRecording launches `scrcpy --record` to capture MP4 video + audio into outDir.
func (m *Manager) StartRecording(tools adb.ToolPaths, serial, outDir string) (string, error) {
	if tools.Scrcpy == "" {
		return "", errors.New("scrcpy.exe not found")
	}
	m.StopRecording()
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	outPath := filepath.Join(outDir, "RelayDeck_"+time.Now().Format("20060102_150405")+".mp4")
	args := []string{"--no-window", "--record=" + outPath}
	if serial != "" {
		args = append([]string{"-s", serial}, args...)
	}
	cmd := adb.CommandHidden(context.Background(), tools.Scrcpy, args...)
	cmd.Dir = filepath.Dir(tools.Scrcpy)
	cmd.Env = toolEnv(tools)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan struct{})
	m.mu.Lock()
	m.recordCmd = cmd
	m.recordDone = done
	m.mu.Unlock()
	m.appLogs.add("Recording started: " + outPath)
	go func() {
		_ = cmd.Wait()
		m.mu.Lock()
		if m.recordCmd == cmd {
			m.recordCmd = nil
			m.recordDone = nil
		}
		m.mu.Unlock()
		m.appLogs.add("Recording saved: " + outPath)
		close(done)
	}()
	return outPath, nil
}

// StopRecording stops the active scrcpy recording process cleanly.
func (m *Manager) StopRecording() {
	m.mu.Lock()
	cmd := m.recordCmd
	done := m.recordDone
	m.mu.Unlock()
	if cmd == nil {
		return
	}
	if cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
		time.Sleep(300 * time.Millisecond)
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

// Shutdown stops scrcpy, recording, and optionally stops gnirehtet when RelayDeck exits.
func (m *Manager) Shutdown(tools adb.ToolPaths, autoStopGnirehtet bool) {
	m.StopRecording()
	m.stopScrcpyInternal()
	if autoStopGnirehtet {
		m.StopGnirehtet(tools)
	}
}

func toolEnv(tools adb.ToolPaths) []string {
	env := os.Environ()
	var dirs []string
	if tools.Dir != "" {
		dirs = append(dirs, tools.Dir)
	}
	if tools.ADB != "" {
		env = setEnv(env, "ADB", tools.ADB)
		adbDir := filepath.Dir(tools.ADB)
		if adbDir != tools.Dir {
			dirs = append(dirs, adbDir)
		}
	}
	if len(dirs) > 0 {
		prefix := strings.Join(dirs, string(os.PathListSeparator))
		curPath := os.Getenv("PATH")
		if curPath != "" {
			env = setEnv(env, "PATH", prefix+string(os.PathListSeparator)+curPath)
		} else {
			env = setEnv(env, "PATH", prefix)
		}
	}
	return env
}

func setEnv(env []string, key, val string) []string {
	upperKey := strings.ToUpper(key) + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(strings.ToUpper(entry), upperKey) {
			if !replaced {
				out = append(out, key+"="+val)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, key+"="+val)
	}
	return out
}

func pipeLines(r io.Reader, emit func(string)) {
	if r == nil {
		return
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for sc.Scan() {
		emit(sc.Text())
	}
}
