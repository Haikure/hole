// hole-core is the stdio host for clients of the shared core. It does not read
// CLI configuration, open a control TCP port, or import the mobile facade.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"hole/core"
	"hole/desktop"
)

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, input io.ReadCloser, output io.WriteCloser, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("hole-core", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	platformName := flags.String("platform", string(core.DevicePlatformDesktop), "")
	var backgroundID string
	flags.Func("background", "", func(id string) error {
		if !desktop.ValidBackgroundID(id) {
			return errors.New("后台核心 ID 需要 16 位十六进制字符串")
		}
		backgroundID = id
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(diagnostics, "用法：hole-core [--platform cli|desktop|Minecraft|phone|wear] [--background ID]\n默认通过 stdin/stdout 收发逐行 JSON。Linux 可通过本机套接字使用独立后台核心，协议见 desktop/README.md。")
			return 0
		}
		fmt.Fprintln(diagnostics, "核心宿主参数无效；使用 --help 查看说明")
		return 2
	}
	platform := core.DevicePlatform(*platformName)
	if flags.NArg() != 0 || !platform.Valid() {
		fmt.Fprintln(diagnostics, "核心宿主参数或平台标识无效；使用 --help 查看说明")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Treat a closed stdout pipe as an I/O error so Core gets its normal cleanup
	// path instead of the process terminating immediately on POSIX SIGPIPE.
	signal.Ignore(syscall.SIGPIPE)
	if backgroundID != "" {
		if err := desktop.ServeBackground(ctx, backgroundID, platform); err != nil && ctx.Err() == nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	reader := processReader{processIO: newProcessIO(), source: input}
	writer := processWriter{processIO: newProcessIO(), target: output}
	// NotifyContext may carry a signal-specific Cause rather than the plain
	// context.Canceled sentinel. A requested process shutdown still exits cleanly.
	if err := desktop.ServeWithPlatform(ctx, reader, writer, platform); err != nil && ctx.Err() == nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	return 0
}
