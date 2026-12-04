package desktop

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	foregroundWindow      = user32.NewProc("GetForegroundWindow")
	windowThread          = user32.NewProc("GetWindowThreadProcessId")
	attachThreadInput     = user32.NewProc("AttachThreadInput")
	bringWindowToTop      = user32.NewProc("BringWindowToTop")
	setForegroundWindow   = user32.NewProc("SetForegroundWindow")
	dwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

// Activate preserves the Windows foreground-lock workaround used by the Rust host.
func Activate(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	foreground, _, _ := foregroundWindow.Call()
	thread, _, _ := windowThread.Call(foreground, 0)
	current := uintptr(windows.GetCurrentThreadId())
	attached := false
	if thread != 0 && thread != current {
		result, _, _ := attachThreadInput.Call(current, thread, 1)
		attached = result != 0
	}
	if attached {
		defer attachThreadInput.Call(current, thread, 0)
	}
	bringWindowToTop.Call(hwnd)
	setForegroundWindow.Call(hwnd)
}

// Wails v3.0.0 has no public runtime setter for the native Windows title-bar
// theme. The frontend supplies its resolved theme, including system changes.
func SetTheme(hwnd uintptr, dark bool) error {
	if hwnd == 0 {
		return fmt.Errorf("窗口尚未初始化")
	}
	var value int32
	if dark {
		value = 1
	}
	result, _, _ := dwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	if int32(result) < 0 {
		// Older Windows 10 builds used attribute 19.
		result, _, _ = dwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	}
	if int32(result) < 0 {
		return fmt.Errorf("窗口主题同步失败: 0x%x", result)
	}
	return nil
}
