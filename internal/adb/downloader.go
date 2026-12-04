package adb

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type ghRelease struct {
	Assets []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// DefaultToolsInstallDir chooses a writable folder for auto-downloaded official tools.
func DefaultToolsInstallDir() string {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "tools")
		if os.MkdirAll(cand, 0o755) == nil {
			return cand
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Downloads", "RelayDeck", "tools")
	}
	return "tools"
}

// DownloadOfficialTools downloads official Windows x64 packages from Genymobile/scrcpy and Genymobile/gnirehtet.
func DownloadOfficialTools(ctx context.Context, destDir string, logFn func(string)) (ToolPaths, error) {
	if destDir == "" {
		destDir = DefaultToolsInstallDir()
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return ToolPaths{}, fmt.Errorf("gagal membuat folder tools: %w", err)
	}

	httpClient := &http.Client{Timeout: 3 * time.Minute}

	scrcpyURL, scrcpyName, err := findScrcpyWin64(ctx, httpClient)
	if err != nil {
		return ToolPaths{}, fmt.Errorf("failed to resolve scrcpy release: %w", err)
	}
	if logFn != nil {
		logFn("Downloading official release: " + scrcpyName)
	}
	if err := downloadAndExtractZip(ctx, httpClient, scrcpyURL, destDir); err != nil {
		return ToolPaths{}, fmt.Errorf("failed to download scrcpy: %w", err)
	}

	gnirehtetURL, gnirehtetName, err := findReleaseAsset(ctx, httpClient,
		"https://api.github.com/repos/Genymobile/gnirehtet/releases/latest",
		"gnirehtet-rust-win64-", ".zip")
	if err != nil {
		gnirehtetURL = "https://github.com/Genymobile/gnirehtet/releases/download/v2.5.1/gnirehtet-rust-win64-v2.5.1.zip"
		gnirehtetName = "gnirehtet-rust-win64-v2.5.1.zip"
	}
	if logFn != nil {
		logFn("Downloading official release: " + gnirehtetName)
	}
	if err := downloadAndExtractZip(ctx, httpClient, gnirehtetURL, destDir); err != nil {
		return ToolPaths{}, fmt.Errorf("failed to download gnirehtet: %w", err)
	}

	return DiscoverTools(destDir), nil
}

func findScrcpyWin64(ctx context.Context, hc *http.Client) (string, string, error) {
	if u, name, err := findReleaseAsset(ctx, hc,
		"https://api.github.com/repos/Genymobile/scrcpy/releases/latest",
		"scrcpy-win64-", ".zip"); err == nil {
		return u, name, nil
	}
	// Fallback via web redirect (avoids GitHub API rate limits).
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/Genymobile/scrcpy/releases/latest", nil)
	if err == nil {
		req.Header.Set("User-Agent", "RelayDeck/1.0")
		if resp, err := hc.Do(req); err == nil {
			_ = resp.Body.Close()
			if tag := filepath.Base(resp.Request.URL.Path); strings.HasPrefix(tag, "v") {
				name := fmt.Sprintf("scrcpy-win64-%s.zip", tag)
				return fmt.Sprintf("https://github.com/Genymobile/scrcpy/releases/download/%s/%s", tag, name), name, nil
			}
		}
	}
	return "https://github.com/Genymobile/scrcpy/releases/download/v5.0.1/scrcpy-win64-v5.0.1.zip", "scrcpy-win64-v5.0.1.zip", nil
}

func findReleaseAsset(ctx context.Context, hc *http.Client, apiURL, prefix, suffix string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "RelayDeck/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := hc.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return "", "", err
	}
	for _, a := range rel.Assets {
		if strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, suffix) {
			return a.BrowserDownloadURL, a.Name, nil
		}
	}
	return "", "", errors.New("asset win64 tidak ditemukan di rilis terbaru")
}

func downloadAndExtractZip(ctx context.Context, hc *http.Client, url, destDir string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RelayDeck/1.0")

	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d saat mengunduh", resp.StatusCode)
	}

	tmp, err := os.CreateTemp("", "relaydeck-dl-*.zip")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return extractZipFlattened(tmpPath, destDir)
}

func extractZipFlattened(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	// Detect common single top-level directory inside archive (ignoring explicit directory entries).
	topDir := ""
	allShareTop := false
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		parts := strings.Split(strings.Trim(f.Name, "/"), "/")
		if len(parts) < 2 {
			allShareTop = false
			break
		}
		if topDir == "" {
			topDir = parts[0]
			allShareTop = true
		} else if parts[0] != topDir {
			allShareTop = false
			break
		}
	}

	cleanDest := filepath.Clean(destDir)
	for _, f := range r.File {
		relName := strings.TrimLeft(f.Name, "/")
		if allShareTop && topDir != "" {
			relName = strings.TrimPrefix(relName, topDir+"/")
		}
		if relName == "" {
			continue
		}

		target := filepath.Join(cleanDest, filepath.FromSlash(relName))
		if !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) && target != cleanDest {
			return fmt.Errorf("path zip tidak aman: %s", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		_ = rc.Close()
		_ = out.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}
