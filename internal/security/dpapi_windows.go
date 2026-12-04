package security

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("DPAPI 数据不能为空")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	runtime.KeepAlive(data)
	if err != nil {
		return nil, errors.New("Windows DPAPI 加解密失败，可能需要主密码解锁")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	buffer := unsafe.Slice(output.Data, int(output.Size))
	result := append([]byte{}, buffer...)
	if !protect {
		wipe(buffer)
	}
	return result, nil
}
