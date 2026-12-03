//go:build !windows

package adb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// CommandHidden creates a background exec.Cmd on non-Windows platforms.
func CommandHidden(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

// CommandGUI creates an exec.Cmd for GUI subprocesses on non-Windows platforms.
func CommandGUI(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

// KillImageWindows is a no-op on non-Windows platforms.
func KillImageWindows(imageName string) {}

// OpenFolderSelect opens a folder in the OS file manager when available.
func OpenFolderSelect(path string) error {
	clean := filepath.Clean(path)
	dir := clean
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		dir = filepath.Dir(clean)
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", dir).Start()
	default:
		return exec.Command("xdg-open", dir).Start()
	}
}
