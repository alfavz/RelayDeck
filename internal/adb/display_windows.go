//go:build windows

package adb

import (
	"fmt"
	"math"
	"syscall"
)

var (
	user32Disp           = syscall.NewLazyDLL("user32.dll")
	procGetSystemMetrics = user32Disp.NewProc("GetSystemMetrics")
	procGetDpiForSystem  = user32Disp.NewProc("GetDpiForSystem")
)

// DisplayProfile describes the host monitor resolution and proportional Android DPI.
type DisplayProfile struct {
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	ScalePct       int    `json:"scalePct"`
	AndroidDPI     int    `json:"androidDpi"`
	NewDisplaySpec string `json:"newDisplaySpec"`
}

// DetectDisplay reads the primary Windows monitor physical resolution and DPI scaling.
func DetectDisplay() DisplayProfile {
	w, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	h, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	width := int(w)
	height := int(h)
	if width <= 0 || height <= 0 {
		width, height = 1920, 1080
	}

	winDPI := 96
	if err := procGetDpiForSystem.Find(); err == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d > 0 {
			winDPI = int(d)
		}
	}
	scalePct := int(math.Round(float64(winDPI) * 100.0 / 96.0))
	androidDPI := int(math.Round(160.0 * float64(winDPI) / 96.0))
	if androidDPI < 120 {
		androidDPI = 120
	} else if androidDPI > 480 {
		androidDPI = 480
	}

	return DisplayProfile{
		Width:          width,
		Height:         height,
		ScalePct:       scalePct,
		AndroidDPI:     androidDPI,
		NewDisplaySpec: fmt.Sprintf("%dx%d/%d", width, height, androidDPI),
	}
}
