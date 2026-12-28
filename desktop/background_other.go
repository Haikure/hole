//go:build !linux

package desktop

import (
	"context"
	"errors"

	"hole/core"
)

func ServeBackground(context.Context, string, core.DevicePlatform) error {
	return errors.New("后台核心仅支持 Linux")
}
