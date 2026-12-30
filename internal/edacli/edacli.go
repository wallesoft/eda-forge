// Package edacli 封装嘉立创EDA 专业版（JLCEDA / EasyEDA Pro）自带的官方 CLI，
// 采用「每次调用起一个进程」（exec-per-call）的方式驱动桌面编辑器，无需第三方桥。
//
// 本文件负责最底层的一块：定位可执行文件、探测 CLI 能力（--help 版本探针）、
// 以及连通性自检 doctor。上层 read / write / ensureopen 复用这里的 Client。
//
// CLI 约定（实测）：
//   - 子命令 stdout 通常是一条 JSON 信封 {ok,value,logs,error}；失败时可能是裸文本
//     EXECUTION_ERROR: ...，解析需同时兜住两种形态。
//   - doctor  → value:{endpoint,connected,bridgeVersion,versionMatch}
//   - --help  → 纯文本（非 JSON），首行含产品名+版本号，用作能力/版本探针（不需编辑器在跑）
//
// 设计取舍：所有外部进程调用都过 Runner 缝，单测注入假 Runner 即可脱离真 EDA 断言时序。
package edacli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// EnvPath 显式指定 EDA CLI 可执行文件的环境变量；设置后视为用户已消歧，直接采用。
const EnvPath = "LCEDA_PRO_PATH"

// MinCLIVersion 官方 CLI 的最低支持版本（低于此版本的桌面端不随带可用 CLI）。
const MinCLIVersion = "4.1.70"

// CallTimeout 单次 CLI 进程调用的外层超时：CLI 自身有 --timeout 内闸，这里再兜一层
// 防止进程卡死不返回。取 50s，为长仪式链（open→轮询→读）留足预算。
const CallTimeout = 50 * time.Second

// cliVersionRe 从 --help 头（如 "JLCEDA Pro 4.1.123.abcdef01"）抓取三段式版本号。
var cliVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

// Runner 是进程执行缝：realRun 为真实实现，单测注入假实现即可脱离真 EDA 断言。
type Runner func(ctx context.Context, exe string, args ...string) (stdout, stderr string, err error)

// Install 一个探测到的已装 EDA 版本（大陆版 lceda-pro / 国际版 easyeda-pro 可能并存）。
type Install struct {
	Distribution string `json:"distribution"`
	Path         string `json:"path"`
}

// Detect 是 --help 版本探针的结果。
type Detect struct {
	Distribution string `json:"distribution"`
	Version      string `json:"version,omitempty"` // 从 --help 头解析
	Header       string `json:"header,omitempty"`  // --help 首行（人读产品名+版本）
	CLICapable   bool   `json:"cliCapable"`        // --help 有输出（CLI 能跑）
	MeetsMin     bool   `json:"meetsMin"`          // 版本 >= MinCLIVersion
}

// DoctorStatus 是连通性自检结果：CLI 回信封字段 + 本地并入的版本探针/歧义标记/人读结论。
type DoctorStatus struct {
	Endpoint      string `json:"endpoint"`
	Connected     bool   `json:"connected"`
	BridgeVersion string `json:"bridgeVersion"`
	VersionMatch  bool   `json:"versionMatch"`

	// 以下字段 CLI 信封里没有，由本包并入。
	Detect        Detect    `json:"detect"`
	Installations []Install `json:"installations,omitempty"`
	Ambiguous     bool      `json:"ambiguous,omitempty"`
	Outline       string    `json:"outline,omitempty"` // 人读一句话结论
}

// Client 是官方 CLI 的一次定位结果 + 调用入口。exe 为定位到的可执行文件路径。
type Client struct {
	exe           string
	run           Runner
	installations []Install
	// sourceCache：SCH_Source* 源数据写 API 能力闸的惰性缓存（doc api 不需编辑器在跑，
	// 一次算好复用；指针区分「没探过」与「探过但不支持」，测试新建实例即天然重置）。
	sourceMu    sync.Mutex
	sourceCache *bool
}

// NewClient 用给定可执行文件与 Runner 直接构造 Client，绕过 Locate 的自动探测。
// 供两类场景使用：单测注入假 Runner 脱离真 EDA 断言（ensureopen 等上层复用），
// 以及调用方自带进程执行策略。run 为空则回落到真实 exec。
func NewClient(exe string, run Runner) *Client {
	if run == nil {
		run = realRun
	}
	return &Client{exe: exe, run: run}
}

// Locate 按 env → 常见安装路径 → PATH 的顺序定位 EDA CLI 可执行文件。
// env 显式指定且有效即视为用户已选定，直接返回；否则收集所有已装版本，
// 取优先级最高者为主，同时保留全部候选用于双版消歧。未找到返回可读错误。
func Locate() (*Client, error) {
	if p := os.Getenv(EnvPath); p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return &Client{exe: filepath.Clean(p), run: realRun}, nil
		}
		// env 指向无效：不直接失败，继续自动探测。
	}

	candidates := defaultCandidates()
	for _, name := range []string{"lceda-pro", "easyeda-pro"} {
		if p, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, p)
		}
	}

	var installs []Install
	seen := map[string]bool{}
	for _, c := range candidates {
		fi, err := os.Stat(c)
		if err != nil || fi.IsDir() {
			continue
		}
		dist := DistributionOf(c)
		if seen[dist] {
			continue
		}
		seen[dist] = true
		installs = append(installs, Install{Distribution: dist, Path: filepath.Clean(c)})
	}
	if len(installs) == 0 {
		return nil, fmt.Errorf("未检测到嘉立创EDA 专业版（lceda-pro / easyeda-pro）："+
			"请确认已安装，或设置环境变量 %s 指向其可执行文件", EnvPath)
	}
	return &Client{exe: installs[0].Path, run: realRun, installations: installs}, nil
}

// defaultCandidates 返回当前平台上常见的 EDA 安装位置（不含任何用户私有路径）。
func defaultCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		if la := os.Getenv("LOCALAPPDATA"); la != "" {
			out = append(out, filepath.Join(la, "Programs", "lceda-pro", "lceda-pro.exe"))
			out = append(out, filepath.Join(la, "Programs", "easyeda-pro", "easyeda-pro.exe"))
		}
		out = append(out,
			`C:\Program Files\lceda-pro\lceda-pro.exe`,
			`C:\Program Files\easyeda-pro\easyeda-pro.exe`,
			`C:\Program Files (x86)\lceda-pro\lceda-pro.exe`,
		)
		return out
	case "darwin":
		return []string{
			"/Applications/lceda-pro.app/Contents/MacOS/lceda-pro",
			"/Applications/EasyEDA Pro.app/Contents/MacOS/easyeda-pro",
		}
	default:
		return []string{
			"/opt/lceda-pro/lceda-pro",
			"/opt/easyeda-pro/easyeda-pro",
			"/usr/local/bin/lceda-pro",
		}
	}
}

// Path 返回定位到的可执行文件路径。
func (c *Client) Path() string { return c.exe }

// Distribution 返回主可执行文件对应的发行版。
func (c *Client) Distribution() string { return DistributionOf(c.exe) }

// Installations 返回全部探测到的候选版本。
func (c *Client) Installations() []Install { return c.installations }

// Ambiguous 是否并存多个版本（供上层消歧：两版账号/数据可能不同）。
func (c *Client) Ambiguous() bool { return len(c.installations) > 1 }

// DistributionOf 按可执行文件名判发行版（省一次进程，不靠 --help）。
func DistributionOf(exe string) string {
	// 同时识别 / 与 \：Linux 上 filepath.Base 不认反斜杠，会把整条 Windows 路径
	// 当成文件名（曾致 ubuntu CI 腿红）。跨平台采集到的路径在此一律取到真主干。
	if i := strings.LastIndexAny(exe, "/\\"); i >= 0 {
		exe = exe[i+1:]
	}
	base := strings.ToLower(exe)
	base = strings.TrimSuffix(base, ".exe")
	switch {
	case strings.HasPrefix(base, "lceda"):
		return "lceda-pro"
	case strings.HasPrefix(base, "easyeda"):
		return "easyeda-pro"
	default:
		return base
	}
}

// helpText 跑 `<exe> --help` 拿原始文本（不需编辑器在跑）。--help 是纯文本非 JSON 信封，
// 故不走 call()，直接用 Runner 缝（单测注入假 Runner 即可脱离真 CLI）。
func (c *Client) helpText(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	stdout, stderr, err := c.run(ctx, c.exe, "--help")
	if err != nil && strings.TrimSpace(stdout) == "" {
		return "", fmt.Errorf("--help 执行失败: %s", strings.TrimSpace(firstLine(stderr+" "+err.Error())))
	}
	return stdout, nil
}

// Detect 跑一次 --help 版本探针，解析发行版/版本/是否达最低闸。
func (c *Client) Detect(ctx context.Context) Detect {
	d := Detect{Distribution: c.Distribution()}
	text, err := c.helpText(ctx)
	if err != nil {
		d.Header = err.Error()
		return d
	}
	d.CLICapable = strings.TrimSpace(text) != ""
	d.Header = firstNonEmptyLine(text)
	if v := cliVersionRe.FindString(text); v != "" {
		d.Version = v
		d.MeetsMin = VersionAtLeast(v, MinCLIVersion)
	}
	return d
}

// Doctor 执行 `doctor` 子命令做连通性自检，并并入本地版本探针、双版歧义与人读结论。
func (c *Client) Doctor(ctx context.Context) (DoctorStatus, error) {
	st := DoctorStatus{
		Detect:        c.Detect(ctx),
		Installations: c.installations,
		Ambiguous:     c.Ambiguous(),
	}
	v, err := c.call(ctx, "doctor")
	if err != nil {
		st.Outline = "无法连接 EDA CLI：" + err.Error()
		return st, err
	}
	// 只并入 CLI 回的字段，不动本地已填的 detect/outline。
	var cli struct {
		Endpoint      string `json:"endpoint"`
		Connected     bool   `json:"connected"`
		BridgeVersion string `json:"bridgeVersion"`
		VersionMatch  bool   `json:"versionMatch"`
	}
	if err := json.Unmarshal(v, &cli); err != nil {
		st.Outline = "doctor 应答解析失败"
		return st, fmt.Errorf("doctor 应答解析失败: %w", err)
	}
	st.Endpoint, st.Connected, st.BridgeVersion, st.VersionMatch = cli.Endpoint, cli.Connected, cli.BridgeVersion, cli.VersionMatch
	st.Outline = outline(st)
	return st, nil
}

// outline 生成一句人读结论，供 CLI / 日志直接展示。
func outline(st DoctorStatus) string {
	var b strings.Builder
	if st.Connected {
		fmt.Fprintf(&b, "已连接（bridge %s", st.BridgeVersion)
		if st.VersionMatch {
			b.WriteString("，版本匹配")
		} else {
			b.WriteString("，版本不一致")
		}
		b.WriteString("）")
	} else {
		b.WriteString("未连接：请确认 EDA 编辑器已启动且 CLI 可用")
	}
	if !st.Detect.MeetsMin && st.Detect.Version != "" {
		fmt.Fprintf(&b, "；版本 %s 低于最低支持 %s", st.Detect.Version, MinCLIVersion)
	}
	if st.Ambiguous {
		b.WriteString("；检测到多个版本，需消歧")
	}
	return b.String()
}

// ===== 进程执行与信封解析 =====

func realRun(ctx context.Context, exe string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	var so, se bytes.Buffer
	cmd.Stdout = &so
	cmd.Stderr = &se
	err := cmd.Run()
	out := so.String()
	// CLI 以非零码退出但给出了 JSON 信封时，交给信封解析判成败。
	if err != nil && strings.Contains(out, `"ok"`) {
		return out, se.String(), nil
	}
	return out, se.String(), err
}

// envelope CLI 统一应答形状。
type envelope struct {
	OK    bool            `json:"ok"`
	Value json.RawMessage `json:"value"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// call 跑一次 CLI（进程外闸取 CallTimeout）并把 stdout 收成 JSON 信封，返回 value 原始字节。
func (c *Client) call(ctx context.Context, args ...string) (json.RawMessage, error) {
	return c.callWith(ctx, CallTimeout, args...)
}

// callWith 是 call 的可调外闸形态：timeout 决定进程级 context 超时。invoke 会让它略大于
// CLI 内层 --timeout，确保 CLI 先优雅返回错误信封，而非被 exec 强杀成裸失败。
// 失败三类路径都回可读错误：进程失败 / EXECUTION_ERROR 裸文本 / 信封 ok=false。
func (c *Client) callWith(ctx context.Context, timeout time.Duration, args ...string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdout, stderr, err := c.run(ctx, c.exe, args...)
	if err != nil && !strings.Contains(stdout, `"ok"`) {
		return nil, fmt.Errorf("CLI 执行失败 %v: %s", args[0], strings.TrimSpace(firstLine(stderr+" "+err.Error())))
	}
	line := lastNonEmpty(stdout)
	if line == "" {
		return nil, fmt.Errorf("CLI %v 无输出（stderr: %s）", args[0], strings.TrimSpace(stderr))
	}
	if strings.HasPrefix(line, "EXECUTION_ERROR") {
		return nil, fmt.Errorf("EDA API 执行错误: %s", strings.TrimSpace(strings.TrimPrefix(line, "EXECUTION_ERROR:")))
	}
	var env envelope
	if json.Unmarshal([]byte(line), &env) != nil {
		return nil, fmt.Errorf("CLI %v 输出非 JSON: %.200s", args[0], line)
	}
	if !env.OK {
		if env.Error != nil && (env.Error.Code != "" || env.Error.Message != "") {
			code := env.Error.Code
			if code == "" {
				code = "UNKNOWN"
			}
			return nil, fmt.Errorf("CLI %v 失败 [%s]: %s", args[0], code, strings.TrimSpace(env.Error.Message))
		}
		return nil, fmt.Errorf("CLI %v 返回失败: %.200s", args[0], strings.TrimSpace(string(env.Value)))
	}
	return env.Value, nil
}

// ===== invoke 护栏 =====

// codeInlineMax 是 --code 内联的字节上限。exec 直传 argv 不经 shell，但 Windows
// CreateProcess 命令行限约 32767 字符，官方 CLI 超限会「进程未起即失败」。留足余量给
// 其余 argv；超过则自动落临时文件走 --code-file（官方对大/生成代码的正解），用完即删。
const codeInlineMax = 16 * 1024

// 超时分三闸：CLI 内层 --timeout（默认 30s、上限 30min）先行，进程外闸在其上加一段兜底，
// 保证 CLI 有机会优雅返回错误信封，而不是被 exec 强杀成裸失败。
const (
	DefaultInvokeTimeoutMS = 30000
	MaxInvokeTimeoutMS     = 30 * 60 * 1000
	invokeOuterSlack       = 5 * time.Second
)

// buildInvokeArgs 组 `invoke --session --timeout` 公共前缀（与 code 载体无关，
// 单测可脱离临时文件断言入参形状）。
func buildInvokeArgs(sessionID string, timeoutMS int) []string {
	return []string{"invoke", "--session", sessionID, "--timeout", fmt.Sprint(timeoutMS)}
}

// clampInvokeTimeout 把用户超时收敛到 (0, MaxInvokeTimeoutMS]，非正回落默认值。
func clampInvokeTimeout(ms int) int {
	if ms <= 0 {
		return DefaultInvokeTimeoutMS
	}
	if ms > MaxInvokeTimeoutMS {
		return MaxInvokeTimeoutMS
	}
	return ms
}

// Invoke 在指定会话执行 JS（EDA API 全集入口），走默认内层超时。
func (c *Client) Invoke(ctx context.Context, sessionID, code string) (json.RawMessage, error) {
	return c.InvokeWithArgs(ctx, sessionID, code, nil, DefaultInvokeTimeoutMS)
}

// InvokeWithTimeout 允许为已知会慢/挂起的调用指定内层 --timeout（毫秒）。
func (c *Client) InvokeWithTimeout(ctx context.Context, sessionID, code string, timeoutMS int) (json.RawMessage, error) {
	return c.InvokeWithArgs(ctx, sessionID, code, nil, timeoutMS)
}

// InvokeInto 执行并把 value 反序列化进 into（默认超时）。
func (c *Client) InvokeInto(ctx context.Context, sessionID, code string, into any) error {
	v, err := c.Invoke(ctx, sessionID, code)
	if err != nil {
		return err
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(v, into)
}

// InvokeIntoWithTimeout 是 InvokeInto 的短超时形态：用于已知会挂起的 API
// （如某就绪探针在图页已激活时永不返回），让降级在秒级发生而非吃满外闸。
func (c *Client) InvokeIntoWithTimeout(ctx context.Context, sessionID, code string, timeoutMS int, into any) error {
	v, err := c.InvokeWithTimeout(ctx, sessionID, code, timeoutMS)
	if err != nil {
		return err
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(v, into)
}

// InvokeWithArgs 是完整形态：可选 --args（必须是 JSON 对象，代码内经 __CLI__.args 读取，
// 把大/不可信数据走结构化通道，免拼进 JS 字面量）。小代码 --code 内联，超阈值自动 --code-file。
func (c *Client) InvokeWithArgs(ctx context.Context, sessionID, code string, args json.RawMessage, timeoutMS int) (json.RawMessage, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("invoke 需要 sessionID（先用 session list 解析，或经 ensureOpen 打开工程）")
	}
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("invoke 代码为空")
	}
	if len(args) > 0 {
		var probe any
		if err := json.Unmarshal(args, &probe); err != nil {
			return nil, fmt.Errorf("--args 不是合法 JSON: %w", err)
		}
		if _, isObj := probe.(map[string]any); !isObj {
			return nil, fmt.Errorf("--args 必须是 JSON 对象（官方：非对象拒绝），收到 %T", probe)
		}
	}
	tms := clampInvokeTimeout(timeoutMS)
	argv := buildInvokeArgs(sessionID, tms)
	if len(args) > 0 {
		argv = append(argv, "--args", string(args))
	}
	outer := time.Duration(tms)*time.Millisecond + invokeOuterSlack
	if len(code) <= codeInlineMax {
		argv = append(argv, "--code", code)
		return c.callWith(ctx, outer, argv...)
	}
	// 大代码：落临时文件走 --code-file，用完即删。
	tmp, err := os.CreateTemp("", "eda-forge-invoke-*.js")
	if err != nil {
		return nil, fmt.Errorf("创建 invoke 临时文件失败: %w", err)
	}
	path := filepath.ToSlash(tmp.Name())
	defer os.Remove(tmp.Name())
	if _, werr := tmp.WriteString(code); werr != nil {
		tmp.Close()
		return nil, fmt.Errorf("写 invoke 临时文件失败: %w", werr)
	}
	if cerr := tmp.Close(); cerr != nil {
		return nil, fmt.Errorf("关闭 invoke 临时文件失败: %w", cerr)
	}
	argv = append(argv, "--code-file", path)
	return c.callWith(ctx, outer, argv...)
}

// ===== Source API 能力闸（写侧 batchModify 迁移快路径的门）=====

// sourceProbeClass 是能力闸探测的目标类：源数据元件写 API。
const sourceProbeClass = "SCH_SourcePrimitiveComponent"

// SourceCapable 判定当前 EDA 是否暴露 SCH_Source* 源数据写 API（写侧批量改属性迁移
// 快路径的能力闸）。用 doc api（不需编辑器在跑）探 sourceProbeClass 是否下发 update
// 方法，一次结果惰性缓存（sourceCache *bool 指针区分「没探过」与「探过但不支持」，
// 与 Detect 的 --help 分层同源）。不支持（旧版 / 裁剪版）则上层回落 canvas 现路径，
// 保证零回归。
func (c *Client) SourceCapable(ctx context.Context) bool {
	c.sourceMu.Lock()
	if c.sourceCache != nil {
		out := *c.sourceCache
		c.sourceMu.Unlock()
		return out
	}
	c.sourceMu.Unlock()

	v := c.probeSourceCapable(ctx)
	c.sourceMu.Lock()
	cp := v
	c.sourceCache = &cp
	c.sourceMu.Unlock()
	return v
}

// probeSourceCapable 跑一次 doc api 探测：sourceProbeClass 有 update 方法即视为可用。
// 任何失败（进程错误 / EXECUTION_ERROR / 非 JSON / 无 methods）都保守回 false——
// 能力闸宁可不命中走兜底，也不误判走未验证的快路径。
func (c *Client) probeSourceCapable(ctx context.Context) bool {
	v, err := c.call(ctx, "doc", "api", "--class-name", sourceProbeClass)
	if err != nil {
		return false
	}
	var d struct {
		Methods []struct {
			Name string `json:"name"`
		} `json:"methods"`
	}
	if json.Unmarshal(v, &d) != nil {
		return false
	}
	for _, m := range d.Methods {
		if m.Name == "update" {
			return true
		}
	}
	return false
}

// ===== 会话 =====

// Session 是一条编辑器会话（含用户 GUI 窗口——「解读当前图」的入口）。
type Session struct {
	SessionID string  `json:"sessionId"`
	Status    string  `json:"status"` // alive / closed
	Headless  bool    `json:"headless"`
	Origin    string  `json:"origin"` // user（GUI 窗口）/ cli
	Path      *string `json:"path"`
	Title     *string `json:"title"`
}

// Sessions 列出编辑器全部会话（session list）。invoke 需要一个 sessionId 作靶子，
// GUI 打开的窗口会出现在这里，是「不额外开工程、直接解读当前图」的入口。
func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	v, err := c.call(ctx, "session", "list")
	if err != nil {
		return nil, err
	}
	var out []Session
	err = json.Unmarshal(v, &out)
	return out, err
}

// Open 打开一个 .eprj2 工程（open --path）并返回 sessionId。
// 注意：sessionId 只代表窗口/session 已建立，工程内容仍在异步加载；此时直接读会拿到
// 空清单/未就绪。真正的「可读」须再经就绪轮询与图页激活仪式（见 internal/ensureopen）。
func (c *Client) Open(ctx context.Context, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("open 需要工程路径")
	}
	v, err := c.call(ctx, "open", "--path", filepath.ToSlash(path))
	if err != nil {
		return "", err
	}
	var o struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(v, &o); err != nil {
		return "", fmt.Errorf("open 返回解析失败: %w", err)
	}
	if strings.TrimSpace(o.SessionID) == "" {
		return "", fmt.Errorf("open 未返回 sessionId: %.200s", v)
	}
	return o.SessionID, nil
}

// ===== 小工具 =====

// VersionAtLeast 按点分数字段比较 semver 前缀，a >= b 返回 true。非数字段按 0 处理。
func VersionAtLeast(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		ai, bi := 0, 0
		if i < len(as) {
			ai = atoiPrefix(as[i])
		}
		if i < len(bs) {
			bi = atoiPrefix(bs[i])
		}
		if ai != bi {
			return ai > bi
		}
	}
	return true
}

// atoiPrefix 取字符串前导整数（尾部字母如 "123.abcdef" 的 "123" 部分已在上游按段切分）。
func atoiPrefix(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			return t
		}
	}
	return ""
}

func lastNonEmpty(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}
