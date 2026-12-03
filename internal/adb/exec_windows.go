//go:build windows

package adb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const createNoWindow = 0x08000000

// CommandHidden creates an exec.Cmd with no console window on Windows.
func CommandHidden(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	return cmd
}

// CommandGUI creates an exec.Cmd that hides any attached console while allowing GUI/SDL windows (e.g. scrcpy).
func CommandGUI(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow,
	}
	return cmd
}

// KillImageWindows terminates any lingering process by image name without flashing a console.
func KillImageWindows(imageName string) {
	if imageName == "" {
		return
	}
	cmd := exec.Command("taskkill", "/IM", imageName, "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	_ = cmd.Run()
}

// OpenFolderSelect opens Windows Explorer at path (selecting file if path is a file).
func OpenFolderSelect(path string) error {
	clean := filepath.Clean(path)
	info, err := os.Stat(clean)
	if err == nil && !info.IsDir() {
		cmd := exec.Command("explorer.exe", "/select,"+clean)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
		return cmd.Start()
	}
	if err != nil {
		_ = os.MkdirAll(clean, 0o755)
	}
	cmd := exec.Command("explorer.exe", clean)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd.Start()
}
