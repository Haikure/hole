package core

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI uses the current user's credentials. Unix mode bits do not express an ACL.
func privateSeedFile(_ os.FileInfo) bool { return true }

func encodeSeed(seed []byte) []byte { return protectSeed(seed, false) }
func decodeSeed(raw []byte) []byte  { return protectSeed(raw, true) }

func protectSeed(raw []byte, decrypt bool) []byte {
	if len(raw) == 0 {
		return nil
	}
	input := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	b := unsafe.Slice(out.Data, out.Size)
	defer clear(b)
	return append([]byte(nil), b...)
}
