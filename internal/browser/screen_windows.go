package browser

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

// Virtual screen metrics (every monitor together).
const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
)

func metric(i int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(i))
	return int(int32(r))
}

// screen returns the rectangle that covers every monitor.
func screen() Rect {
	x, y := metric(smXVirtualScreen), metric(smYVirtualScreen)
	return Rect{Left: x, Top: y, Right: x + metric(smCXVirtualScreen), Bottom: y + metric(smCYVirtualScreen)}
}

// windowsOf returns the visible top-level windows of a process.
func windowsOf(pid int) ([]Rect, error) {
	var out []Rect
	cb := syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var owner uint32
		if _, err := windows.GetWindowThreadProcessId(h, &owner); err != nil || int(owner) != pid {
			return 1
		}
		if !windows.IsWindowVisible(h) {
			return 1
		}
		var r struct{ L, T, R, B int32 }
		if ok, _, _ := procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r))); ok != 0 {
			out = append(out, Rect{Left: int(r.L), Top: int(r.T), Right: int(r.R), Bottom: int(r.B)})
		}
		return 1
	})
	if err := windows.EnumWindows(cb, nil); err != nil {
		return nil, err
	}
	return out, nil
}

var procGetForegroundWindow = user32.NewProc("GetForegroundWindow")

// foregroundPID returns the process that owns the foreground window.
func foregroundPID() int {
	h, _, _ := procGetForegroundWindow.Call()
	if h == 0 {
		return 0
	}
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	return int(pid)
}
