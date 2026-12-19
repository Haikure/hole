//go:build unix

package core

import (
	"os"
	"syscall"
)

func privateSeedFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0077 == 0
}

func encodeSeed(seed []byte) []byte { return seed }
func decodeSeed(raw []byte) []byte  { return raw }
