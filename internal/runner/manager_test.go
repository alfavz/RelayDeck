package runner

import (
	"reflect"
	"testing"

	"relaydeck/internal/config"
)

func TestBuildScrcpyArgs(t *testing.T) {
	adem := BuildScrcpyArgs("adem", config.CustomPresetConfig{}, "R9RYA07L6PA")
	wantAdem := []string{"-s", "R9RYA07L6PA", "-S", "-w", "--max-fps=20", "-m", "1080", "-b", "2M", "--no-audio"}
	if !reflect.DeepEqual(adem, wantAdem) {
		t.Fatalf("adem args mismatch: got %v want %v", adem, wantAdem)
	}

	normal := BuildScrcpyArgs("normal", config.CustomPresetConfig{}, "")
	if len(normal) != 0 {
		t.Fatalf("expected empty args for normal without serial, got %v", normal)
	}

	custom := BuildScrcpyArgs("custom", config.CustomPresetConfig{
		ScreenOff:   false,
		StayAwake:   true,
		NoAudio:     true,
		MaxFPS:      45,
		MaxSize:     1440,
		BitrateMbps: 6,
	}, "")
	wantCustom := []string{"-w", "--max-fps=45", "-m", "1440", "-b", "6M", "--no-audio"}
	if !reflect.DeepEqual(custom, wantCustom) {
		t.Fatalf("custom args mismatch: got %v want %v", custom, wantCustom)
	}
}

func TestLogRingBound(t *testing.T) {
	m := NewManager()
	for i := 0; i < maxLogEntries+25; i++ {
		m.LogApp("baris log")
	}
	logs := m.Logs()
	if len(logs.App) != maxLogEntries {
		t.Fatalf("expected %d entries, got %d", maxLogEntries, len(logs.App))
	}
	m.ClearLogs("app")
	if len(m.Logs().App) != 0 {
		t.Fatalf("expected cleared app logs")
	}
}
