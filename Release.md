### ✨ 新增功能

**支持编译并在鸿蒙 PC（HarmonyOS PC）上运行**

* 新增 `ohos:arm64` 构建目标（`./build.sh ohos` / `make build-ohos`）：以标准 Go `GOOS=linux CGO_ENABLED=0` 产出纯 Go 静态 ELF，再写入 4096 字节对齐的 `.codesign` 自签名段；内置纯 Go 自签名器 `cmd/ohossign`，不依赖 DevEco Studio / Java，产物可被 SDK 的 `binary-sign-tool display-sign` 识别为自签；`./build.sh github <version>` 发布流水线会自动带上 `gfs_<version>_ohos_arm64`；
* 运行期通过 `uname(2)` 的 sysname 识别鸿蒙内核，跳过 go-service 的安装/服务菜单，直接按 gofs 命令行语义前台运行：无参数只读服务当前目录，支持 `-A`、`-a`、`-p` 等 gofs 全部参数，也兼容 `r`/`run` 启动方式；
* 自动适配鸿蒙系统的 CA 证书路径（`/etc/ssl/certs/cacert.pem`、`/etc/security/certificates`），HTTPS 请求无需手动设置 `SSL_CERT_FILE`。

### 🐞 修复与改进

* 在尚未写入内嵌配置的二进制上执行 `gfs r` 时退回前台命令行模式，不再直接报“程序未签名～”；
* 前台命令行模式不注入升级/卸载/重启入口，避免没有服务宿主时点击按钮触发空指针。

---
