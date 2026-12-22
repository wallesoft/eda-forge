// Command edaforge 是 eda-forge 的自跑 CLI 入口（无模型也能跑，便于评审复现）。
//
// 当前进度（M1 片1）：已接 doctor —— 定位嘉立创EDA 官方 CLI、探测版本、自检连通性。
// 后续按里程碑逐步移植 snapshot / summarize（读侧）→ 写侧 → 库存参照。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// version 由构建注入（-ldflags "-X main.version=..."），缺省为骨架占位。
var version = "0.0.0-m1"

func usage() {
	fmt.Fprintln(os.Stderr, `eda-forge — 嘉立创EDA 专业版 CLI 自动化（设计 ↔ 物料台账）

用法:
  edaforge [command]

命令:
  doctor     检测 EDA CLI 与连接状态（-json 输出机器可读信封）
  version    打印版本

路线图（后续里程碑）:
  snapshot   读取当前工程结构与原理图/图页清单
  summarize  读取网表并在进程内裁剪为预算内摘要
  reserve    抽取 BOM 并落成库存预约

详见 README.md 与 CHANGELOG.md。话题 #嘉立创EDA AI生态热身赛`)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("eda-forge", version)
		usage()
		os.Exit(0)
	}

	switch os.Args[1] {
	case "-h", "--help", "help":
		usage()
		return
	case "-v", "--version", "version":
		fmt.Println("eda-forge", version)
		return
	case "doctor":
		os.Exit(runDoctor(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "尚未实现: %q（见 CHANGELOG 路线图）\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

// runDoctor 定位 EDA CLI 并做连通性自检，输出人读结论（默认）或 JSON 信封（-json）。
// 退出码：0=已连接；1=定位/自检失败；2=已定位但未连接（提示先打开编辑器）。
func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "以 JSON 输出完整诊断")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		if *jsonOut {
			emitJSON(map[string]any{"ok": false, "error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, "定位失败:", err)
		}
		return 1
	}

	st, err := client.Doctor(ctx)
	if *jsonOut {
		emitJSON(map[string]any{
			"ok":      err == nil,
			"path":    client.Path(),
			"status":  st,
			"error":   errString(err),
			"version": version,
		})
	} else {
		fmt.Println("EDA CLI :", client.Path())
		fmt.Println("发行版  :", st.Detect.Distribution, "版本", orDash(st.Detect.Version))
		if client.Ambiguous() {
			fmt.Println("检测到多个安装版本（需消歧）:")
			for _, in := range st.Installations {
				fmt.Printf("  - %s  %s\n", in.Distribution, in.Path)
			}
		}
		fmt.Println("结论    :", st.Outline)
	}
	if err != nil {
		return 1
	}
	if !st.Connected {
		return 2
	}
	return 0
}

func emitJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
