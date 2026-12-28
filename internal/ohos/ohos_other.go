//go:build !linux

package ohos

// IsHarmonyOS 在非 Linux 平台上恒为 false（鸿蒙 PC 产物以 GOOS=linux 构建）。
func IsHarmonyOS() bool { return false }

// PrepareSystemCerts 在非 Linux 平台上无事可做。
func PrepareSystemCerts() {}
