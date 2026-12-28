//go:build linux

package ohos

import (
	"os"
	"runtime"
	"strings"
	"syscall"
)

// IsHarmonyOS 判断当前进程是否运行在鸿蒙（HarmonyOS / OpenHarmony）内核上。
//
// 标准 Go 工具链没有 openharmony 这个 GOOS：用 GOOS=linux 编出的二进制
// 在鸿蒙 PC 上可以运行，但 runtime.GOOS 仍然是 "linux"。鸿蒙内核的
// uname(2) 返回的 sysname 是 "HarmonyOS"（不是 "Linux"），因此用它来区分。
func IsHarmonyOS() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return false
	}
	return isHarmonyOSName(utsToString(u.Sysname[:]))
}

// PrepareSystemCerts 让 crypto/x509 能找到鸿蒙系统里的 CA 证书。
//
// Go 在 Linux 上只会依次找 Debian/RedHat/Alpine 等常见路径；鸿蒙的证书包
// 放在 /etc/ssl/certs/cacert.pem（/etc 指向 /system/etc）或
// /system/etc/security/certificates，不在默认文件名列表里。这里只在
// 标准路径都不存在且用户没有显式设置环境变量时补上。
func PrepareSystemCerts() {
	if os.Getenv("SSL_CERT_FILE") == "" {
		found := false
		for _, p := range []string{
			"/etc/ssl/certs/ca-certificates.crt",
			"/etc/pki/tls/certs/ca-bundle.crt",
			"/etc/ssl/ca-bundle.pem",
			"/etc/pki/tls/cacert.pem",
			"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
			"/etc/ssl/cert.pem",
		} {
			if _, err := os.Stat(p); err == nil {
				found = true
				break
			}
		}
		if !found {
			for _, p := range []string{
				"/etc/ssl/certs/cacert.pem",
				"/system/etc/ssl/certs/cacert.pem",
			} {
				if _, err := os.Stat(p); err == nil {
					_ = os.Setenv("SSL_CERT_FILE", p)
					break
				}
			}
		}
	}
	if os.Getenv("SSL_CERT_DIR") == "" {
		dirs := []string{"/etc/ssl/certs", "/etc/pki/tls/certs"}
		for _, d := range []string{"/etc/security/certificates", "/system/etc/security/certificates"} {
			if fi, err := os.Stat(d); err == nil && fi.IsDir() {
				dirs = append(dirs, d)
			}
		}
		if len(dirs) > 2 {
			_ = os.Setenv("SSL_CERT_DIR", strings.Join(dirs, ":"))
		}
	}
}

func isHarmonyOSName(name string) bool {
	switch name {
	case "HarmonyOS", "OpenHarmony", "OHOS":
		return true
	}
	return false
}

func utsToString(field []int8) string {
	buf := make([]byte, 0, len(field))
	for _, c := range field {
		if c == 0 {
			break
		}
		buf = append(buf, byte(c))
	}
	return string(buf)
}
