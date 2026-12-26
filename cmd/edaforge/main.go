// Command edaforge 是 eda-forge 的自跑 CLI 入口（无模型也能跑，便于评审复现）。
//
// 当前进度：读侧 doctor/sessions/invoke/snapshot/summarize/netlist；归档 archive
// （save/verify/restore）；写侧 batch-modify 批量改属性。BOM→库存 reserve 库层已
// 具备，CLI 接线见路线图。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/wallesoft/eda-forge/internal/edacli"
	"github.com/wallesoft/eda-forge/internal/ensureopen"
	"github.com/wallesoft/eda-forge/internal/snapshot"
)

// version 由构建注入（-ldflags "-X main.version=..."），缺省为骨架占位。
var version = "0.0.0-m1"

func usage() {
	fmt.Fprintln(os.Stderr, `eda-forge — 嘉立创EDA 专业版 CLI 自动化（设计 ↔ 物料台账）

用法:
  edaforge [command]

命令:
  doctor     检测 EDA CLI 与连接状态（-json 输出机器可读信封）
  sessions   列出编辑器会话（含用户 GUI 窗口）
  invoke     在指定会话执行 eda.* JS（EDA API 全集入口）
             edaforge invoke [--session ID | --latest] [--timeout ms] [--args JSON] <code>
             code 也可从标准输入管道传入
  snapshot   读取会话工程结构 + 原理图/图页清单（--session ID | --latest，-json）
  summarize  读取网表并在进程内裁剪为预算内整板摘要（--session ID | --latest，-json）
  netlist    下钻查单个网络/器件的连接（--net 名 | --designator 位号，--session/--latest，-json）
  archive    工程快照归档 / 校验 / 恢复（磁盘上的 .eprj2/.eprj3 文件，非编辑器结构；标志需置于路径前）
             edaforge archive save    [--dest DIR] [--label L] [-json] <eprj>
             edaforge archive verify  [--sha HEX] [-json] <snapshot>         # 缺 --sha 读同名 .json sidecar
             edaforge archive restore [-json] <snapshot>                     # 经 CLI open --path 恢复到编辑器
  batch-modify 写侧批量改器件属性（Source 快路径 + canvas 兜底；需真 EDA）
             edaforge batch-modify --project <eprj> [--page 名] --ops <ops.json> [-json] [--dry-run]
             --dry-run 只读预览现值与影响面（CHANGE/SAME/MISS），绝不写入
             ops.json = [{"designator":"R1","prop":"Value","newValue":"10k"}, ...]
  version    打印版本

路线图（后续里程碑）:
  reserve     BOM→库存预约（库层已备，CLI 待接）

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
	case "sessions":
		os.Exit(runSessions(os.Args[2:]))
	case "invoke":
		os.Exit(runInvoke(os.Args[2:]))
	case "snapshot":
		os.Exit(runSnapshot(os.Args[2:]))
	case "summarize":
		os.Exit(runSummarize(os.Args[2:]))
	case "netlist":
		os.Exit(runNetlist(os.Args[2:]))
	case "archive":
		os.Exit(runArchive(os.Args[2:]))
	case "batch-modify":
		os.Exit(runBatchModify(os.Args[2:]))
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

// runSessions 列出编辑器全部会话，便于挑选 invoke 的目标 sessionId。
func runSessions(args []string) int {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "以 JSON 输出会话数组")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}
	ss, err := client.Sessions(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "会话枚举失败:", err)
		return 1
	}
	if *jsonOut {
		emitJSON(ss)
		return 0
	}
	if len(ss) == 0 {
		fmt.Println("（EDA 编辑器里没有打开的会话）")
		return 0
	}
	for _, s := range ss {
		label := orDash(valueOr(s.Title, s.Path))
		fmt.Printf("%-24s origin=%-5s status=%-7s headless=%-5v %s\n",
			s.SessionID, orDash(s.Origin), orDash(s.Status), s.Headless, label)
	}
	return 0
}

// runInvoke 在指定会话执行 eda.* JS，把 CLI 信封的 value 原样打印。
func runInvoke(args []string) int {
	fs := flag.NewFlagSet("invoke", flag.ContinueOnError)
	sess := fs.String("session", "", "目标会话 ID（缺省配合 --latest 自动选取）")
	latest := fs.Bool("latest", false, "自动选第一个 origin=user 且 alive 的会话")
	timeoutMS := fs.Int("timeout", edacli.DefaultInvokeTimeoutMS, "内层 --timeout（毫秒，上限 30min）")
	argsJSON := fs.String("args", "", "--args：JSON 对象，代码内经 __CLI__.args 读取（可选）")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	code := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if code == "" {
		if b, _ := io.ReadAll(os.Stdin); len(b) > 0 {
			code = strings.TrimSpace(string(b))
		}
	}
	if code == "" {
		fmt.Fprintln(os.Stderr, "缺少代码：位置参数传入或用管道从 stdin 提供")
		return 1
	}

	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}

	sid := strings.TrimSpace(*sess)
	if sid == "" && *latest {
		ss, serr := client.Sessions(ctx)
		if serr != nil {
			fmt.Fprintln(os.Stderr, "会话枚举失败:", serr)
			return 1
		}
		sid = pickUserSession(ss)
		if sid == "" {
			fmt.Fprintln(os.Stderr, "未找到可复用的 GUI 会话（请先在 EDA 里打开工程，或显式 --session）")
			return 2
		}
	}
	if sid == "" {
		fmt.Fprintln(os.Stderr, "需要 --session <id> 或 --latest（先跑 sessions 查看）")
		return 1
	}

	var aj json.RawMessage
	if s := strings.TrimSpace(*argsJSON); s != "" {
		aj = json.RawMessage(s)
	}

	v, err := client.InvokeWithArgs(ctx, sid, code, aj, *timeoutMS)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invoke 失败:", err)
		return 1
	}
	emitJSON(map[string]any{"session": sid, "value": json.RawMessage(v)})
	return 0
}

// runSnapshot 读取指定会话的工程结构快照（读图第一步）。
func runSnapshot(args []string) int {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	sess := fs.String("session", "", "目标会话 ID（缺省配合 --latest 自动选取）")
	latest := fs.Bool("latest", true, "自动选 GUI 会话（默认开）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出快照")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}
	sid := strings.TrimSpace(*sess)
	if sid == "" && *latest {
		ss, serr := client.Sessions(ctx)
		if serr != nil {
			fmt.Fprintln(os.Stderr, "会话枚举失败:", serr)
			return 1
		}
		sid = pickUserSession(ss)
	}
	if sid == "" {
		fmt.Fprintln(os.Stderr, "需要 --session <id> 或有可复用的 GUI 会话（先跑 sessions 查看）")
		return 2
	}

	snap, err := client.Snapshot(ctx, sid)
	if err != nil {
		fmt.Fprintln(os.Stderr, "snapshot 失败:", err)
		return 1
	}
	if *jsonOut {
		emitJSON(snap)
		return 0
	}
	fmt.Println("会话    :", sid)
	fmt.Println("就绪态  :", orDash(snap.ReadyState))
	if snap.ReadyState != "" && snap.ReadyState != "ready" {
		fmt.Println("提示    : 工程可能仍在异步加载，清单或不完整（完整 ensureOpen 仪式于 M2 补齐）")
	}
	fmt.Println("工程    :", orDash(projectName(snap.Project)))
	fmt.Println("原理图  :", len(snap.Schematics), "张 / 图页", snap.PageCount(), "面")
	for _, sch := range snap.Schematics {
		names := make([]string, 0, len(sch.Pages))
		for _, p := range sch.Pages {
			names = append(names, orDash(p.Name))
		}
		fmt.Printf("  - %s%s  [%s]\n", orDash(sch.Name), boardSuffix(sch.Board), strings.Join(names, ", "))
	}
	return 0
}

// runSummarize 读取指定会话当前激活原理图的整板网表摘要（读侧理解入口）。
func runSummarize(args []string) int {
	fs := flag.NewFlagSet("summarize", flag.ContinueOnError)
	sess := fs.String("session", "", "目标会话 ID（缺省配合 --latest 自动选取）")
	latest := fs.Bool("latest", true, "自动选 GUI 会话（默认开）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出摘要")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}
	sid := strings.TrimSpace(*sess)
	if sid == "" && *latest {
		ss, serr := client.Sessions(ctx)
		if serr != nil {
			fmt.Fprintln(os.Stderr, "会话枚举失败:", serr)
			return 1
		}
		sid = pickUserSession(ss)
	}
	if sid == "" {
		fmt.Fprintln(os.Stderr, "需要 --session <id> 或有可复用的 GUI 会话（先跑 sessions 查看）")
		return 2
	}

	sum, err := client.Summarize(ctx, sid)
	if err != nil {
		fmt.Fprintln(os.Stderr, "summarize 失败:", err)
		return 1
	}
	if *jsonOut {
		emitJSON(sum)
		return 0
	}
	fmt.Println("会话    :", sid)
	fmt.Printf("器件    : %d 个", sum.CompCount)
	if sum.CompsTruncated {
		fmt.Print("（样本已截断）")
	}
	fmt.Println()
	fmt.Printf("网络    : %d 个（样本 %d）", sum.NetCount, sum.NetsSampled)
	if sum.Truncated {
		fmt.Print("  [预算收敛]")
	}
	fmt.Println()
	if sum.PinnedCompsZero > 0 {
		fmt.Printf("提示    : %d 个器件无引脚连接（可能悬空/未布）\n", sum.PinnedCompsZero)
	}
	fmt.Println("器件样本:")
	for _, cp := range sum.Comps {
		fmt.Printf("  %-6s %-14s [%s] %d pin\n", orDash(cp.Designator), orDash(cp.Name), orDash(cp.Footprint), cp.Pins)
	}
	fmt.Println("网络样本:")
	for _, n := range sum.NetList() {
		fmt.Printf("  %-14s %s\n", n, strings.Join(sum.NetsSample[n], " "))
	}
	return 0
}

// runNetlist 在指定会话下钻查询网表切片（--net 网络名 / --designator 位号；皆空回结构自检）。
func runNetlist(args []string) int {
	fs := flag.NewFlagSet("netlist", flag.ContinueOnError)
	sess := fs.String("session", "", "目标会话 ID（缺省配合 --latest 自动选取）")
	latest := fs.Bool("latest", true, "自动选 GUI 会话（默认开）")
	net := fs.String("net", "", "下钻：网络名（返回该网络的 pin 清单）")
	designator := fs.String("designator", "", "下钻：器件位号（返回该器件各 pin 的连接）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出切片")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}
	sid := strings.TrimSpace(*sess)
	if sid == "" && *latest {
		ss, serr := client.Sessions(ctx)
		if serr != nil {
			fmt.Fprintln(os.Stderr, "会话枚举失败:", serr)
			return 1
		}
		sid = pickUserSession(ss)
	}
	if sid == "" {
		fmt.Fprintln(os.Stderr, "需要 --session <id> 或有可复用的 GUI 会话（先跑 sessions 查看）")
		return 2
	}

	r, err := client.Netlist(ctx, sid, *net, *designator)
	if err != nil {
		fmt.Fprintln(os.Stderr, "netlist 失败:", err)
		return 1
	}
	if *jsonOut {
		emitJSON(r)
		return 0
	}
	switch r.Mode {
	case "overview":
		fmt.Println("会话    :", sid)
		fmt.Println("形态    : 结构自检（未指定 --net / --designator）")
		fmt.Printf("器件数  : %d / pin 总数 %d\n", r.CompCount, r.PinTotal)
		fmt.Println("顶层键  :", strings.Join(r.TopKeys, ", "))
		if r.Hint != "" {
			fmt.Println("提示    :", r.Hint)
		}
	case "net":
		fmt.Printf("网络 %s：%d 个 pin\n", r.Net, r.PinCount)
		for _, p := range r.Pins {
			fmt.Printf("  %-6s pin %-4s (%s)\n", orDash(p.Designator), orDash(p.Pin), orDash(p.PinName))
		}
	case "component":
		if r.Error != "" {
			fmt.Println("结果    :", r.Error)
			return 1
		}
		fmt.Printf("器件 %s 连接：\n", orDash(r.Designator))
		for _, pin := range sortedKeys(r.Connections) {
			fmt.Printf("  pin %-4s → %s\n", pin, orDash(r.Connections[pin]))
		}
	}
	return 0
}

// sortedKeys 返回 map 键的升序切片，使下钻连接表输出稳定可复现。
func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// projectName 从工程信息原始 JSON 里取可读名（name 优先，回落 uuid）。
func projectName(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		if n, ok := m["name"].(string); ok && n != "" {
			return n
		}
		if u, ok := m["uuid"].(string); ok {
			return u
		}
	}
	return ""
}

func boardSuffix(b string) string {
	if b == "" {
		return ""
	}
	return " (板 " + b + ")"
}

// pickUserSession 选第一个用户 GUI 且存活的会话；无则退回第一个存活会话。
func pickUserSession(ss []edacli.Session) string {
	for _, s := range ss {
		if s.Origin == "user" && s.Status == "alive" {
			return s.SessionID
		}
	}
	for _, s := range ss {
		if s.Status == "alive" {
			return s.SessionID
		}
	}
	return ""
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

func valueOr(a, b *string) string {
	if a != nil && *a != "" {
		return *a
	}
	if b != nil {
		return *b
	}
	return ""
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// runArchive 派发工程快照归档子命令：save（落盘）/ verify（完整性核对）/ restore（恢复到编辑器）。
// 与读侧 snapshot 命令不同——那读的是编辑器里的工程结构，这里操作的是磁盘上的 .eprj2/.eprj3 文件。
func runArchive(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "archive 需要子命令：save / verify / restore")
		return 2
	}
	switch args[0] {
	case "save":
		return runArchiveSave(args[1:])
	case "verify":
		return runArchiveVerify(args[1:])
	case "restore":
		return runArchiveRestore(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "未知 archive 子命令: %q（save / verify / restore）\n", args[0])
		return 2
	}
}

// runArchiveSave 把 .eprj2/.eprj3 工程归档为快照（纯文件操作，脱 EDA 亦可跑），
// 顺带在同目录写 <快照名>.json sidecar（存 Info），供 archive verify 免带 --sha 自动核对。
func runArchiveSave(args []string) int {
	fs := flag.NewFlagSet("archive save", flag.ContinueOnError)
	dest := fs.String("dest", ".", "快照输出目录")
	label := fs.String("label", "", "标签（拼进快照文件名，自动净化非法字符）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出归档信息")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	src := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if src == "" {
		fmt.Fprintln(os.Stderr, "缺少源工程路径：archive save <eprj2|eprj3>")
		return 1
	}
	info, err := snapshot.Save(src, *dest, *label)
	if err != nil {
		fmt.Fprintln(os.Stderr, "归档失败:", err)
		return 1
	}
	if err := writeSidecar(info); err != nil {
		fmt.Fprintln(os.Stderr, "归档已成但 sidecar 写入失败（verify 需显式 --sha）:", err)
	}
	if *jsonOut {
		emitJSON(info)
		return 0
	}
	fmt.Println("快照    :", info.SnapshotPath)
	fmt.Println("源工程  :", info.SourcePath)
	fmt.Printf("大小    : %d 字节\n", info.SizeBytes)
	fmt.Println("SHA-256 :", info.SHA256)
	fmt.Println("sidecar :", info.SnapshotPath+".json")
	return 0
}

// runArchiveVerify 重算快照 SHA-256 与期望值比对。--sha 显式给定优先；否则读同名
// .json sidecar。命中回 0，不匹配回 1（提示可能损坏/被篡改）。
func runArchiveVerify(args []string) int {
	fs := flag.NewFlagSet("archive verify", flag.ContinueOnError)
	sha := fs.String("sha", "", "期望 SHA-256（缺省读 <快照>.json sidecar）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出校验结果")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	snap := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if snap == "" {
		fmt.Fprintln(os.Stderr, "缺少快照路径：archive verify <snapshot> [--sha HEX]")
		return 1
	}
	want := strings.TrimSpace(*sha)
	if want == "" {
		info, err := readSidecar(snap)
		if err != nil {
			fmt.Fprintln(os.Stderr, "未给 --sha 且 sidecar 读取失败:", err)
			return 1
		}
		want = info.SHA256
	}
	ok, err := snapshot.Verify(snap, want)
	if err != nil {
		fmt.Fprintln(os.Stderr, "校验失败:", err)
		return 1
	}
	if *jsonOut {
		emitJSON(map[string]any{"snapshotPath": snap, "sha256": want, "ok": ok})
		if ok {
			return 0
		}
		return 1
	}
	if ok {
		fmt.Println("校验通过:", snap)
		return 0
	}
	fmt.Fprintln(os.Stderr, "校验不通过（内容与归档时不一致，可能损坏/被篡改）:", snap)
	return 1
}

// runArchiveRestore 用官方 CLI open --path 把快照在编辑器中打开（需 EDA 运行）。
func runArchiveRestore(args []string) int {
	fs := flag.NewFlagSet("archive restore", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "以 JSON 输出恢复结果")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	snap := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if snap == "" {
		fmt.Fprintln(os.Stderr, "缺少快照路径：archive restore <snapshot>")
		return 1
	}
	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}
	info, err := snapshot.Restore(ctx, client, snap)
	if err != nil {
		fmt.Fprintln(os.Stderr, "恢复失败:", err)
		return 1
	}
	if *jsonOut {
		emitJSON(info)
		return 0
	}
	fmt.Println("已恢复  :", info.ProjectPath)
	fmt.Println("新会话  :", info.SessionID)
	fmt.Println("提示    : 工程内容仍在异步加载，读结构前建议先走 ensureOpen 仪式（snapshot 命令）")
	return 0
}

// writeSidecar 把归档 Info 落到 <快照路径>.json，供后续 verify 免带 --sha。
func writeSidecar(info snapshot.Info) error {
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(info.SnapshotPath+".json", append(b, '\n'), 0o644)
}

// readSidecar 读回 <快照路径>.json 的 Info（校验时取期望 SHA-256）。
func readSidecar(snapshotPath string) (snapshot.Info, error) {
	var info snapshot.Info
	b, err := os.ReadFile(snapshotPath + ".json")
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return info, err
	}
	if strings.TrimSpace(info.SHA256) == "" {
		return info, fmt.Errorf("sidecar 缺 sha256")
	}
	return info, nil
}

// runBatchModify 写侧批量改器件属性：读 ops JSON → ensureopen.Manager.BatchModify
// （Source 能力闸自动择路：支持走同源回读快路径，否则 canvas 兜底）。需真 EDA 运行。
// 前置校验（缺 project/ops、读文件失败、JSON 非法、空 ops）均在定位 EDA 之前完成，零进程。
func runBatchModify(args []string) int {
	fs := flag.NewFlagSet("batch-modify", flag.ContinueOnError)
	project := fs.String("project", "", "工程文件路径（.eprj2/.eprj3）")
	page := fs.String("page", "", "图页名（多页消歧，可省）")
	opsFile := fs.String("ops", "", "操作 JSON 文件：[{designator,prop,newValue}, ...]")
	jsonOut := fs.Bool("json", false, "以 JSON 输出修改摘要")
	dryRun := fs.Bool("dry-run", false, "只读预览：显示每器件现值与是否会变，绝不写入")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if strings.TrimSpace(*project) == "" {
		fmt.Fprintln(os.Stderr, "缺少 --project 工程路径")
		return 1
	}
	if strings.TrimSpace(*opsFile) == "" {
		fmt.Fprintln(os.Stderr, "缺少 --ops 操作文件")
		return 1
	}
	b, err := os.ReadFile(*opsFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取 ops 失败:", err)
		return 1
	}
	var ops []ensureopen.ModifyOp
	if err := json.Unmarshal(b, &ops); err != nil {
		fmt.Fprintln(os.Stderr, "解析 ops 失败（期望 [{designator,prop,newValue}]）:", err)
		return 1
	}
	if len(ops) == 0 {
		fmt.Fprintln(os.Stderr, "ops 为空：无待执行修改")
		return 1
	}
	ctx := context.Background()
	client, err := edacli.Locate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "定位失败:", err)
		return 1
	}
	m := ensureopen.New(client)
	var sum ensureopen.ModifySummary
	if *dryRun {
		sum, err = m.BatchModifyDryRun(ctx, *project, *page, ops)
	} else {
		sum, err = m.BatchModify(ctx, *project, *page, ops)
	}
	if err != nil {
		if *dryRun {
			fmt.Fprintln(os.Stderr, "预览失败:", err)
		} else {
			fmt.Fprintln(os.Stderr, "批量修改失败:", err)
		}
		return 1
	}
	if *jsonOut {
		emitJSON(sum)
		if sum.Failed > 0 {
			return 1
		}
		return 0
	}
	if *dryRun {
		fmt.Printf("模式    : dry-run（只读预览，未写入）\n")
		fmt.Printf("路径    : %s\n", sum.Path)
		fmt.Printf("总计    : %d / 将变更 %d / 找不到 %d\n", sum.Total, sum.Modified, sum.Failed)
		for _, r := range sum.Results {
			if !r.OK {
				fmt.Printf("  [%-6s] %-6s %s  ← %s\n", "MISS", orDash(r.Designator), orDash(r.Prop), r.Error)
				continue
			}
			tag := "SAME"
			if r.WillChange {
				tag = "CHANGE"
			}
			fmt.Printf("  [%-6s] %-6s %s: %v → %s\n", tag, orDash(r.Designator), orDash(r.Prop), r.Current, r.NewValue)
		}
	} else {
		fmt.Printf("路径    : %s\n", sum.Path)
		fmt.Printf("总计    : %d / 成功 %d / 失败 %d\n", sum.Total, sum.Modified, sum.Failed)
		for _, r := range sum.Results {
			status := "OK"
			switch {
			case !r.OK:
				status = "FAIL"
			case sum.Path == "source" && !r.Verified:
				status = "OK?"
			}
			line := fmt.Sprintf("  [%-4s] %-6s %s = %s", status, orDash(r.Designator), orDash(r.Prop), r.NewValue)
			if r.Error != "" {
				line += "  ← " + r.Error
			}
			fmt.Println(line)
		}
	}
	if sum.Failed > 0 {
		return 1
	}
	return 0
}
