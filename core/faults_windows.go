package core

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func init() {
	socketErrorAliases = map[syscall.Errno]syscall.Errno{
		syscall.EADDRINUSE:   windows.WSAEADDRINUSE,
		syscall.EACCES:       windows.WSAEACCES,
		syscall.ECONNREFUSED: windows.WSAECONNREFUSED,
		syscall.ENETUNREACH:  windows.WSAENETUNREACH,
		syscall.EHOSTUNREACH: windows.WSAEHOSTUNREACH,
		syscall.ETIMEDOUT:    windows.WSAETIMEDOUT,
		syscall.ECONNRESET:   windows.WSAECONNRESET,
		syscall.ECONNABORTED: windows.WSAECONNABORTED,
	}
}
