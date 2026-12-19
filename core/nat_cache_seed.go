package core

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

func cacheSeedDir(device DevicePlatform) string {
	if runtime.GOOS == "android" {
		return ""
	}
	if dir := os.Getenv("HOLE_NAT_CACHE_DIR"); filepath.IsAbs(dir) {
		return dir
	}
	name := "hole"
	switch device {
	case DevicePlatformDesktop:
		name = "hole-desktop"
	case DevicePlatformMinecraft:
		name = "hole-minecraft"
	case DevicePlatformCLI:
	default:
		return ""
	}
	base := os.Getenv("XDG_STATE_HOME")
	if runtime.GOOS == "windows" {
		base = os.Getenv("LOCALAPPDATA")
	} else if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "state")
	}
	if !filepath.IsAbs(base) {
		return ""
	}
	return filepath.Join(base, name)
}

func loadNATCacheSeed(device DevicePlatform) []byte {
	dir := cacheSeedDir(device)
	if dir == "" || os.MkdirAll(dir, 0700) != nil {
		return nil
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !privateSeedFile(info) {
		return nil
	}
	path := filepath.Join(dir, "nat-cache.key")
	for range 2 {
		info, err := os.Lstat(path)
		replace := err == nil
		if replace {
			if !info.Mode().IsRegular() || !privateSeedFile(info) || info.Size() > 4096 {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if seed := decodeSeed(raw); len(seed) == 32 {
				return seed
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil
		}

		seed := make([]byte, 32)
		rand.Read(seed)
		raw := encodeSeed(seed)
		if len(raw) == 0 {
			return nil
		}
		tmp, err := os.CreateTemp(dir, ".nat-key-")
		if err != nil {
			return nil
		}
		_, err = tmp.Write(raw)
		if tmp.Close() != nil || err != nil {
			os.Remove(tmp.Name())
			return nil
		}
		// Publish only complete files. A simultaneous first start reads the winner.
		if replace {
			err = os.Rename(tmp.Name(), path)
		} else {
			err = os.Link(tmp.Name(), path)
		}
		os.Remove(tmp.Name())
		if err == nil {
			return seed
		}
		if !errors.Is(err, os.ErrExist) {
			return nil
		}
	}
	return nil
}
