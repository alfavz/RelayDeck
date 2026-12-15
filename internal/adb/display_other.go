//go:build !windows

package adb

// DisplayProfile describes the host monitor resolution and proportional Android DPI.
type DisplayProfile struct {
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	ScalePct       int    `json:"scalePct"`
	AndroidDPI     int    `json:"androidDpi"`
	NewDisplaySpec string `json:"newDisplaySpec"`
}

// DetectDisplay returns a safe default display profile on non-Windows dev builds.
func DetectDisplay() DisplayProfile {
	return DisplayProfile{
		Width:          1920,
		Height:         1080,
		ScalePct:       100,
		AndroidDPI:     160,
		NewDisplaySpec: "1920x1080/160",
	}
}
