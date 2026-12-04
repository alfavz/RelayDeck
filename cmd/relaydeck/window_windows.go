//go:build windows

package main

import (
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

const (
	gwlpWndProc        = ^uintptr(3)
	swMinimize         = 6
	swMaximize         = 3
	swRestore          = 9
	swpNoSize          = 0x0001
	swpNoMove          = 0x0002
	swpNoZOrder        = 0x0004
	swpFrameChanged    = 0x0020
	wmClose            = 0x0010
	wmSize             = 0x0005
	wmGetMinMaxInfo    = 0x0024
	wmNCCalcSize       = 0x0083
	wmNCHitTest        = 0x0084
	wmNCLButtonDown    = 0x00A1
	htClient           = 1
	htCaption          = 2
	htLeft             = 10
	htRight            = 11
	htTop              = 12
	htTopLeft          = 13
	htTopRight         = 14
	htBottom           = 15
	htBottomLeft       = 16
	htBottomRight      = 17
	monitorDefaultNear = 2
	dwmDarkMode        = 20
	dwmCornerPref      = 33
	dwmRound           = 2
)

var (
	u32                  = syscall.NewLazyDLL("user32.dll")
	dwmapi               = syscall.NewLazyDLL("dwmapi.dll")
	procSetWindowLongPtr = u32.NewProc("SetWindowLongPtrW")
	procCallWindowProc   = u32.NewProc("CallWindowProcW")
	procSetWindowPos     = u32.NewProc("SetWindowPos")
	procGetWindowRect    = u32.NewProc("GetWindowRect")
	procGetClientRect    = u32.NewProc("GetClientRect")
	procShowWindow       = u32.NewProc("ShowWindow")
	procIsZoomed         = u32.NewProc("IsZoomed")
	procPostMessage      = u32.NewProc("PostMessageW")
	procSendMessage      = u32.NewProc("SendMessageW")
	procReleaseCapture   = u32.NewProc("ReleaseCapture")
	procMonitorFromWin   = u32.NewProc("MonitorFromWindow")
	procGetMonitorInfo   = u32.NewProc("GetMonitorInfoW")
	procSetDpiContext    = u32.NewProc("SetProcessDpiAwarenessContext")
	procSetDpiAware      = u32.NewProc("SetProcessDPIAware")
	procDwmSetAttr       = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmExtendFrame   = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
)

type margins struct {
	Left, Right, Top, Bottom int32
}

type rect struct {
	Left, Top, Right, Bottom int32
}

type point struct {
	X, Y int32
}

type minMaxInfo struct {
	Reserved     point
	MaxSize      point
	MaxPosition  point
	MinTrackSize point
	MaxTrackSize point
}

type ncCalcSizeParams struct {
	Rgrc  [3]rect
	Lppos uintptr
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type winController struct {
	wv       webview2.WebView
	hwnd     uintptr
	origProc uintptr
}

// enableDPIAwareness prevents Windows bitmap upscaling (blurry UI) on 125%/150% laptop displays.
func enableDPIAwareness() {
	const perMonitorAwareV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
	if err := procSetDpiContext.Find(); err == nil {
		if r, _, _ := procSetDpiContext.Call(perMonitorAwareV2); r != 0 {
			return
		}
	}
	if err := procSetDpiAware.Find(); err == nil {
		_, _, _ = procSetDpiAware.Call()
	}
}

func attachCustomWindow(wv webview2.WebView, dark bool) *winController {
	hwnd := uintptr(wv.Window())
	wc := &winController{
		wv:   wv,
		hwnd: hwnd,
	}

	cb := syscall.NewCallback(wc.wndProc)
	orig, _, _ := procSetWindowLongPtr.Call(hwnd, gwlpWndProc, cb)
	wc.origProc = orig

	wc.applyDWM(dark)
	m := margins{Top: 1}
	_, _, _ = procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&m)))
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChanged)

	// Force WebView2 to resize to the full client area after removing the native caption.
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	lParam := uintptr((uint32(cr.Bottom-cr.Top) << 16) | uint32(cr.Right-cr.Left))
	procSendMessage.Call(hwnd, wmSize, 0, lParam)
	return wc
}

func (wc *winController) applyDWM(dark bool) {
	var darkVal uint32
	if dark {
		darkVal = 1
	}
	_, _, _ = procDwmSetAttr.Call(wc.hwnd, dwmDarkMode, uintptr(unsafe.Pointer(&darkVal)), unsafe.Sizeof(darkVal))
	corner := uint32(dwmRound)
	_, _, _ = procDwmSetAttr.Call(wc.hwnd, dwmCornerPref, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
}

func (wc *winController) wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmNCCalcSize:
		if wParam != 0 {
			zoomed, _, _ := procIsZoomed.Call(hwnd)
			if zoomed != 0 {
				params := (*ncCalcSizeParams)(unsafe.Pointer(lParam))
				hMon, _, _ := procMonitorFromWin.Call(hwnd, monitorDefaultNear)
				if hMon != 0 {
					mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
					ok, _, _ := procGetMonitorInfo.Call(hMon, uintptr(unsafe.Pointer(&mi)))
					if ok != 0 {
						params.Rgrc[0] = mi.RcWork
					}
				}
			}
			return 0
		}

	case wmGetMinMaxInfo:
		mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
		mmi.MinTrackSize = point{X: 880, Y: 580}
		return 0

	case wmNCHitTest:
		zoomed, _, _ := procIsZoomed.Call(hwnd)
		if zoomed == 0 {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			var wr rect
			procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
			const border = int32(6)
			onLeft := x >= wr.Left && x < wr.Left+border
			onRight := x <= wr.Right && x > wr.Right-border
			onTop := y >= wr.Top && y < wr.Top+border
			onBottom := y <= wr.Bottom && y > wr.Bottom-border

			switch {
			case onTop && onLeft:
				return htTopLeft
			case onTop && onRight:
				return htTopRight
			case onBottom && onLeft:
				return htBottomLeft
			case onBottom && onRight:
				return htBottomRight
			case onLeft:
				return htLeft
			case onRight:
				return htRight
			case onTop:
				return htTop
			case onBottom:
				return htBottom
			}
		}
		res, _, _ := procCallWindowProc.Call(wc.origProc, hwnd, msg, wParam, lParam)
		if res == 0 {
			return htClient
		}
		return res
	}

	ret, _, _ := procCallWindowProc.Call(wc.origProc, hwnd, msg, wParam, lParam)
	return ret
}

func (wc *winController) Minimize() {
	wc.wv.Dispatch(func() {
		procShowWindow.Call(wc.hwnd, swMinimize)
	})
}

func (wc *winController) ToggleMaximize() {
	wc.wv.Dispatch(func() {
		zoomed, _, _ := procIsZoomed.Call(wc.hwnd)
		if zoomed != 0 {
			procShowWindow.Call(wc.hwnd, swRestore)
		} else {
			procShowWindow.Call(wc.hwnd, swMaximize)
		}
	})
}

func (wc *winController) Close() {
	wc.wv.Dispatch(func() {
		procPostMessage.Call(wc.hwnd, wmClose, 0, 0)
	})
}

func (wc *winController) StartDrag() {
	wc.wv.Dispatch(func() {
		procReleaseCapture.Call()
		procSendMessage.Call(wc.hwnd, wmNCLButtonDown, htCaption, 0)
	})
}

func (wc *winController) SetTheme(dark bool) {
	wc.wv.Dispatch(func() {
		wc.applyDWM(dark)
	})
}
