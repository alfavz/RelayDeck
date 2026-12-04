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

// DownloadProgress reports live progress during official tools download.
type DownloadProgress struct {
	Active     bool   `json:"active"`
	Step       string `json:"step"`
	Percent    int    `json:"percent"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Error      string `json:"error,omitempty"`
	Done       bool   `json:"done"`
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
func DownloadOfficialTools(ctx context.Context, destDir string, logFn func(string), progFn func(DownloadProgress)) (ToolPaths, error) {
	if destDir == "" {
		destDir = DefaultToolsInstallDir()
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return ToolPaths{}, fmt.Errorf("failed to create tools folder: %w", err)
	}

	emit := func(p DownloadProgress) {
		if progFn != nil {
			progFn(p)
		}
	}

	httpClient := &http.Client{Timeout: 4 * time.Minute}

	emit(DownloadProgress{Active: true, Step: "Checking latest scrcpy release...", Percent: 2})
	scrcpyURL, scrcpyName, err := findScrcpyWin64(ctx, httpClient)
	if err != nil {
		return ToolPaths{}, fmt.Errorf("failed to resolve scrcpy release: %w", err)
	}
	if logFn != nil {
		logFn("Downloading official release: " + scrcpyName)
	}
	if err := downloadAndExtractZip(ctx, httpClient, scrcpyURL, destDir, func(readBytes, totalBytes int64) {
		pct := 5
		if totalBytes > 0 {
			pct = 5 + int((readBytes*75)/totalBytes)
		}
		emit(DownloadProgress{
			Active:     true,
			Step:       "Downloading " + scrcpyName,
			Percent:    pct,
			Downloaded: readBytes,
			Total:      totalBytes,
		})
	}); err != nil {
		return ToolPaths{}, fmt.Errorf("failed to download scrcpy: %w", err)
	}

	emit(DownloadProgress{Active: true, Step: "Checking latest gnirehtet release...", Percent: 82})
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
	if err := downloadAndExtractZip(ctx, httpClient, gnirehtetURL, destDir, func(readBytes, totalBytes int64) {
		pct := 84
		if totalBytes > 0 {
			pct = 84 + int((readBytes*14)/totalBytes)
		}
		emit(DownloadProgress{
			Active:     true,
			Step:       "Downloading " + gnirehtetName,
			Percent:    pct,
			Downloaded: readBytes,
			Total:      totalBytes,
		})
	}); err != nil {
		return ToolPaths{}, fmt.Errorf("failed to download gnirehtet: %w", err)
	}

	emit(DownloadProgress{Active: true, Step: "Verifying extracted tools...", Percent: 99})
	tools := DiscoverTools(destDir)
	emit(DownloadProgress{Active: false, Step: "Ready", Percent: 100, Done: true})
	return tools, nil
}

func findScrcpyWin64(ctx context.Context, hc *http.Client) (string, string, error) {
	if u, name, err := findReleaseAsset(ctx, hc,
		"https://api.github.com/repos/Genymobile/scrcpy/releases/latest",
		"scrcpy-win64-", ".zip"); err == nil {
		return u, name, nil
	}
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
	return "", "", errors.New("win64 asset not found in latest release")
}

type progressReader struct {
	r     io.Reader
	total int64
	read  int64
	last  time.Time
	onPct func(int64, int64)
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.read += int64(n)
		if p.onPct != nil && (time.Since(p.last) >= 120*time.Millisecond || err == io.EOF) {
			p.last = time.Now()
			p.onPct(p.read, p.total)
		}
	}
	return n, err
}

func downloadAndExtractZip(ctx context.Context, hc *http.Client, url, destDir string, onPct func(int64, int64)) error {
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
		return fmt.Errorf("HTTP %d while downloading", resp.StatusCode)
	}

	tmp, err := os.CreateTemp("", "relaydeck-dl-*.zip")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	pr := &progressReader{r: resp.Body, total: resp.ContentLength, onPct: onPct}
	if _, err := io.Copy(tmp, pr); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if onPct != nil {
		onPct(pr.read, pr.read)
	}

	return extractZipFlattened(tmpPath, destDir)
}

func extractZipFlattened(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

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
			return fmt.Errorf("unsafe zip path: %s", f.Name)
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
