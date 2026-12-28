package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/xxl6097/gfs/internal"
	"github.com/xxl6097/gfs/internal/ohos"
	"github.com/xxl6097/gfs/pkg"
	"github.com/xxl6097/gofs"
)

// RunForeground 以前台命令行模式运行 gofs，不依赖系统服务管理器。
//
// 鸿蒙 PC 没有 systemd / sysv 之类的服务管理器，也没有权限往
// /usr/local 和 /etc 写文件，go-service 的 install 流程走不通。
// 直接运行二进制（或 `gfs r`）时走这里：参数语义与 gofs 命令行一致
// （位置参数为服务目录，其余选项见 --help）。
func RunForeground(args []string) error {
	ohos.PrepareSystemCerts()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := gofs.ParseArgs(args, os.Stdout)
	if err != nil {
		if errors.Is(err, gofs.ErrHelp) {
			return nil
		}
		return err
	}
	version := pkg.AppVersion
	if version == "" {
		version = gofs.Version
	}
	if cfg.ShowVersion {
		fmt.Fprintf(os.Stdout, "gfs %s\n", version)
		return nil
	}
	cfg.Version = version
	return internal.RunCfg(ctx, cfg, nil, os.Stdout, os.Stderr)
}

// foregroundArgs 取出 `gfs r` / `gfs run` 后面的 gofs 参数。
func foregroundArgs() []string {
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "r" || args[0] == "run") {
		args = args[1:]
	}
	return args
}
