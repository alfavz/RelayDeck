//go:build windows

package clipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	_ "image/png"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	cfUnicodeText = 13
	cfDIB         = 8
	gmemMoveable  = 0x0002
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procOpenClip     = user32.NewProc("OpenClipboard")
	procCloseClip    = user32.NewProc("CloseClipboard")
	procEmptyClip    = user32.NewProc("EmptyClipboard")
	procSetClipData  = user32.NewProc("SetClipboardData")
	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	procGlobalFree   = kernel32.NewProc("GlobalFree")
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// SetText copies plain UTF-16 text into the Windows clipboard.
func SetText(text string) error {
	u16 := utf16.Encode([]rune(text + "\x00"))
	byteLen := len(u16) * 2
	buf := make([]byte, byteLen)
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	return setClipboardBytes(cfUnicodeText, buf)
}

// SetPNG decodes pngBytes and writes a 32-bit bottom-up DIB onto the Windows clipboard.
func SetPNG(pngBytes []byte) error {
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return errors.New("dimensi gambar screenshot tidak valid")
	}

	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)

	headerSize := 40
	pixelBytes := w * h * 4
	dib := make([]byte, headerSize+pixelBytes)

	hdr := bitmapInfoHeader{
		Size:        uint32(headerSize),
		Width:       int32(w),
		Height:      int32(h), // positive height => bottom-up DIB rows
		Planes:      1,
		BitCount:    32,
		Compression: 0, // BI_RGB
		SizeImage:   uint32(pixelBytes),
	}
	var hdrBuf bytes.Buffer
	if err := binary.Write(&hdrBuf, binary.LittleEndian, hdr); err != nil {
		return err
	}
	copy(dib[:headerSize], hdrBuf.Bytes())

	// Write bottom-up BGRA pixels.
	for y := 0; y < h; y++ {
		srcY := h - 1 - y
		srcRow := rgba.Pix[srcY*rgba.Stride : srcY*rgba.Stride+w*4]
		dstRow := dib[headerSize+y*w*4 : headerSize+(y+1)*w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			dstRow[off+0] = srcRow[off+2] // B
			dstRow[off+1] = srcRow[off+1] // G
			dstRow[off+2] = srcRow[off+0] // R
			dstRow[off+3] = srcRow[off+3] // A
		}
	}
	return setClipboardBytes(cfDIB, dib)
}

func setClipboardBytes(format uintptr, data []byte) error {
	r, _, err := procOpenClip.Call(0)
	if r == 0 {
		return err
	}
	defer procCloseClip.Call()

	procEmptyClip.Call()

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if hMem == 0 {
		return err
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return err
	}

	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data))
	copy(dst, data)
	procGlobalUnlock.Call(hMem)

	res, _, err := procSetClipData.Call(format, hMem)
	if res == 0 {
		procGlobalFree.Call(hMem)
		return err
	}
	return nil
}
