package main

import (
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/xxl6097/gfs/cmd/app/buffer"
	"github.com/xxl6097/gfs/cmd/app/service"
	"github.com/xxl6097/gfs/internal/ohos"
	"github.com/xxl6097/gfs/pkg"
	"github.com/xxl6097/glog/pkg/z"
	"github.com/xxl6097/go-service/pkg/gs"
	"go.uber.org/zap"
)

func main() {
	if ohos.IsHarmonyOS() {
		if err := runHarmonyOS(os.Args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "gfs: %v\n", err)
			os.Exit(1)
		}
		return
	}
	err := gs.Run(&service.GFSService{})
	z.L().Debug("程序结束", zap.Error(err))
}

// runHarmonyOS 是鸿蒙 PC 的入口。
//
// 鸿蒙 PC 没有 systemd / sysv 服务管理器，也没有权限写 /usr/local 和 /etc，
// go-service 的安装/服务菜单用不了；这里直接按 gofs 命令行语义前台运行：
//
//	gfs                 以只读模式服务当前目录（监听 0.0.0.0:5000）
//	gfs -A ./data       开放全部操作
//	gfs r -A ./data     兼容原来的 r/run 启动习惯
//	gfs --help / -v     查看帮助 / 版本
func runHarmonyOS(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "r", "run":
			args = args[1:]
		case "-v", "v", "version":
			pkg.Version()
			return nil
		case "install", "uninstall", "upgrade", "update", "start", "stop", "restart", "status":
			return fmt.Errorf("鸿蒙 PC 不支持 %q（没有系统服务管理器），请直接前台运行，例如：%s -A /path/to/dir",
				args[0], filepath.Base(os.Args[0]))
		}
	}
	return service.RunForeground(args)
}
