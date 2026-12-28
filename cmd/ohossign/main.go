// Command ohossign 为鸿蒙 PC 可执行 ELF 写入自签名 .codesign 段。
//
// 用法与 DevEco SDK 的 binary-sign-tool 保持一致，只实现自签名模式：
//
//	ohossign sign -inFile INPUT -outFile OUTPUT -selfSign 1
package main

import (
	"fmt"
	"os"

	"github.com/xxl6097/gfs/internal/ohossign"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ohossign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	const usage = "usage: ohossign sign -inFile INPUT -outFile OUTPUT -selfSign 1"
	if len(args) == 0 || args[0] != "sign" {
		return fmt.Errorf("%s", usage)
	}
	values := make(map[string]string, 3)
	for i := 1; i < len(args); {
		name := args[i]
		switch name {
		case "-inFile", "-outFile", "-selfSign":
		default:
			return fmt.Errorf("unknown argument %q; %s", name, usage)
		}
		if _, dup := values[name]; dup {
			return fmt.Errorf("duplicate argument %q", name)
		}
		if i+1 >= len(args) || args[i+1] == "" {
			return fmt.Errorf("missing value for %s", name)
		}
		values[name] = args[i+1]
		i += 2
	}
	if values["-inFile"] == "" || values["-outFile"] == "" || values["-selfSign"] != "1" {
		return fmt.Errorf("%s", usage)
	}
	return ohossign.SignFile(values["-inFile"], values["-outFile"])
}
