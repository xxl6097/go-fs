package internal

import (
	"context"
	"fmt"
	"io"

	"github.com/xxl6097/go-service/pkg/gs/igs"
	"github.com/xxl6097/gofs"
)

func RunCfg(ctx context.Context, cfg *gofs.Config, gs igs.Service, stdout, stderr io.Writer) error {
	opts := []gofs.Option{gofs.WithConfig(cfg)}
	// gs 为 nil 表示前台命令行模式（没有安装成系统服务），此时没有
	// 升级/卸载/重启的宿主实现，不注册对应入口，页面上也不会出现按钮。
	if gs != nil {
		opts = append(opts,
			gofs.WithUpgrader(NewUpgrader(gs)),
			gofs.WithUninstaller(Uninstaller(gs)),
			gofs.WithRestarter(Restarter(gs)))
	}
	srv, err := gofs.New(opts...)
	if err != nil {
		return err
	}
	defer srv.Close()

	if err := srv.Start(); err != nil {
		return err
	}
	srv.Banner(stdout)

	select {
	case <-ctx.Done():
		fmt.Fprintln(stderr, "\ngofs: 正在关闭…")
		shutdownCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), gofs.DefaultShutdownTimeout)
		defer cancel()
		// 关闭超时不算运行失败：连接已被强制断开，提示一句就够了。
		if err := srv.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(stderr, "gofs: %v\n", err)
		}
	case <-srv.Done:
		// 服务自行停止（多半是 Serve 出错），错误由下面的 Wait 返回。
	}
	return srv.Wait()
}
