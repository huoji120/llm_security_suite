package desk

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Bind each saved password to both the Windows user and the pairing tag.
func (a *App) protectClientPassword(data, tag []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 || len(tag) != 64 {
		return nil, errors.New("invalid saved credential")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	entropy := windows.DataBlob{Size: uint32(len(tag)), Data: &tag[0]}
	var output windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&input, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptProtectData(&input, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	raw := unsafe.Slice(output.Data, output.Size)
	defer clear(raw)
	return append([]byte(nil), raw...), nil
}
