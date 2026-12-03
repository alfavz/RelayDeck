//go:build !windows

package clipboard

import "errors"

// SetText is unsupported without OS display integration on non-Windows dev builds.
func SetText(text string) error {
	return errors.New("clipboard OS hanya aktif di Windows")
}

// SetPNG is unsupported without OS display integration on non-Windows dev builds.
func SetPNG(pngBytes []byte) error {
	return errors.New("clipboard gambar hanya aktif di Windows")
}
