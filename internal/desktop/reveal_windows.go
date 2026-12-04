package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	parseDisplayName    = shell32.NewProc("SHParseDisplayName")
	openFolderAndSelect = shell32.NewProc("SHOpenFolderAndSelectItems")
	ole32               = windows.NewLazySystemDLL("ole32.dll")
	initializeCOM       = ole32.NewProc("CoInitializeEx")
	uninitializeCOM     = ole32.NewProc("CoUninitialize")
	freeCOM             = ole32.NewProc("CoTaskMemFree")
)

// RevealFile uses the shell's path API; filenames are never command arguments.
func RevealFile(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("请选择绝对本地路径")
	}
	path = filepath.Clean(path)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("本地文件不存在或无法访问: %w", err)
	}
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errors.New("本地路径无效")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result, _, _ := initializeCOM.Call(0, 2)
	if int32(result) >= 0 {
		defer uninitializeCOM.Call()
	} else if uint32(result) != 0x80010106 {
		return fmt.Errorf("无法初始化文件管理器: 0x%x", uint32(result))
	}
	var item uintptr
	result, _, _ = parseDisplayName.Call(uintptr(unsafe.Pointer(wide)), 0, uintptr(unsafe.Pointer(&item)), 0, 0)
	if int32(result) < 0 {
		return fmt.Errorf("无法定位本地文件: 0x%x", uint32(result))
	}
	defer freeCOM.Call(item)
	result, _, _ = openFolderAndSelect.Call(item, 0, 0, 0)
	if int32(result) < 0 {
		return fmt.Errorf("无法打开所在文件夹: 0x%x", uint32(result))
	}
	return nil
}
