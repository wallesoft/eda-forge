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
	base := strings.ToLower(filepath.Base(exe))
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

// call 跑一次 CLI 并把 stdout 收成 JSON 信封，返回 value 原始字节。
// 失败三类路径都回可读错误：进程失败 / EXECUTION_ERROR 裸文本 / 信封 ok=false。
func (c *Client) call(ctx context.Context, args ...string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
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
