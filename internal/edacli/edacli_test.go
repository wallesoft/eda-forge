package edacli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// out 是一条预置的假进程应答。
type out struct {
	stdout string
	stderr string
	err    error
}

// stub 返回一个 Runner：按首个参数分发预置输出，并把每次调用（exe+args）记进 got。
// 单测借此脱离真 EDA，断言时序与解析，而不触发真实进程。
func stub(outputs map[string]out, got *[][]string) Runner {
	return func(_ context.Context, exe string, args ...string) (string, string, error) {
		*got = append(*got, append([]string{exe}, args...))
		key := ""
		if len(args) > 0 {
			key = args[0]
		}
		o, ok := outputs[key]
		if !ok {
			return "", "", errors.New("unexpected call: " + strings.Join(args, " "))
		}
		return o.stdout, o.stderr, o.err
	}
}

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"4.1.123", "4.1.70", true},
		{"4.1.70", "4.1.70", true},
		{"4.1.69", "4.1.70", false},
		{"4.0.99", "4.1.70", false},
		{"5.0.0", "4.9.9", true},
		{"4.1", "4.1.0", true},
		{"4.1.1", "4.1", true},
	}
	for _, c := range cases {
		if got := VersionAtLeast(c.a, c.b); got != c.want {
			t.Errorf("VersionAtLeast(%q,%q)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestDistributionOf(t *testing.T) {
	cases := map[string]string{
		`C:\Program Files\lceda-pro\lceda-pro.exe`:  "lceda-pro",
		"/Applications/EasyEDA Pro.app/easyeda-pro": "easyeda-pro",
		"LCEDA-PRO.EXE":  "lceda-pro",
		"something-else": "something-else",
		// Regression: the runner may be a Linux/macOS host while the collected
		// path is a Windows one. filepath.Base() does not treat '\\' as a
		// separator there, so DistributionOf must scan both separators itself.
		`D:\soft\lceda-pro\lceda-pro.exe`:  "lceda-pro",
		`C:\x\easyeda-pro\easyeda-pro.exe`: "easyeda-pro",
		"/opt/lceda-pro/bin/LCEDA-PRO":     "lceda-pro",
	}
	for in, want := range cases {
		if got := DistributionOf(in); got != want {
			t.Errorf("DistributionOf(%q)=%q want %q", in, got, want)
		}
	}
}

// TestDetect 验证 --help 版本探针：解析发行版、三段式版本、最低闸判定。
func TestDetect(t *testing.T) {
	var got [][]string
	c := &Client{exe: `C:\x\lceda-pro.exe`, run: stub(map[string]out{
		"--help": {stdout: "JLCEDA Pro 4.1.123.abcdef01\nUsage: lceda-pro <command>\n"},
	}, &got)}

	d := c.Detect(context.Background())
	if d.Distribution != "lceda-pro" {
		t.Errorf("Distribution=%q want lceda-pro", d.Distribution)
	}
	if !d.CLICapable {
		t.Error("CLICapable=false want true")
	}
	if d.Version != "4.1.123" {
		t.Errorf("Version=%q want 4.1.123", d.Version)
	}
	if !d.MeetsMin {
		t.Error("MeetsMin=false want true (4.1.123 >= 4.1.70)")
	}
	if !strings.Contains(d.Header, "JLCEDA Pro") {
		t.Errorf("Header=%q 应含产品名", d.Header)
	}
	if len(got) != 1 || got[0][len(got[0])-1] != "--help" {
		t.Errorf("应调用一次 --help，实得 %v", got)
	}
}

// TestDetectLowVersion 验证低于最低版本时 MeetsMin=false。
func TestDetectLowVersion(t *testing.T) {
	var got [][]string
	c := &Client{exe: "easyeda-pro.exe", run: stub(map[string]out{
		"--help": {stdout: "EasyEDA Pro 3.9.1\n"},
	}, &got)}
	d := c.Detect(context.Background())
	if d.Version != "3.9.1" {
		t.Errorf("Version=%q want 3.9.1", d.Version)
	}
	if d.MeetsMin {
		t.Error("MeetsMin=true want false (3.9.1 < 4.1.70)")
	}
}

// TestDoctorConnected 验证 doctor 连通路径：并入 CLI 信封字段 + 本地探针 + 人读结论。
func TestDoctorConnected(t *testing.T) {
	var got [][]string
	c := &Client{exe: "lceda-pro.exe", run: stub(map[string]out{
		"--help": {stdout: "JLCEDA Pro 4.1.123\n"},
		"doctor": {stdout: `{"ok":true,"value":{"endpoint":"http://127.0.0.1:49620","connected":true,"bridgeVersion":"4.1.123","versionMatch":true}}`},
	}, &got)}

	st, err := c.Doctor(context.Background())
	if err != nil {
		t.Fatalf("Doctor 出错: %v", err)
	}
	if !st.Connected {
		t.Error("Connected=false want true")
	}
	if st.BridgeVersion != "4.1.123" {
		t.Errorf("BridgeVersion=%q want 4.1.123", st.BridgeVersion)
	}
	if !st.VersionMatch {
		t.Error("VersionMatch=false want true")
	}
	if st.Detect.Version != "4.1.123" {
		t.Errorf("Detect.Version=%q want 4.1.123（应并入本地探针）", st.Detect.Version)
	}
	if !strings.Contains(st.Outline, "已连接") {
		t.Errorf("Outline=%q 应含「已连接」", st.Outline)
	}
}

// TestDoctorNotConnected 验证未连通时给出「请先打开 EDA」类结论。
func TestDoctorNotConnected(t *testing.T) {
	var got [][]string
	c := &Client{exe: "lceda-pro.exe", run: stub(map[string]out{
		"--help": {stdout: "JLCEDA Pro 4.1.123\n"},
		"doctor": {stdout: `{"ok":true,"value":{"connected":false}}`},
	}, &got)}

	st, err := c.Doctor(context.Background())
	if err != nil {
		t.Fatalf("Doctor 出错: %v", err)
	}
	if st.Connected {
		t.Error("Connected=true want false")
	}
	if !strings.Contains(st.Outline, "未连接") {
		t.Errorf("Outline=%q 应含「未连接」", st.Outline)
	}
}

// TestDoctorProcessFailure 验证 doctor 进程失败（如编辑器/CLI 不可用）时返回可读错误。
func TestDoctorProcessFailure(t *testing.T) {
	var got [][]string
	c := &Client{exe: "lceda-pro.exe", run: stub(map[string]out{
		"--help": {stdout: "JLCEDA Pro 4.1.123\n"},
		"doctor": {err: errors.New("executable not found")},
	}, &got)}

	st, err := c.Doctor(context.Background())
	if err == nil {
		t.Fatal("期望 doctor 失败返回 error，实得 nil")
	}
	if !strings.Contains(st.Outline, "无法连接 EDA CLI") {
		t.Errorf("Outline=%q 应含「无法连接 EDA CLI」", st.Outline)
	}
}

// TestCallExecutionError 验证 EXECUTION_ERROR 裸文本被翻译成可读错误。
func TestCallExecutionError(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: "EXECUTION_ERROR: eda.sch_Netlist is not a function"},
	}, &got)}

	_, err := c.call(context.Background(), "invoke", "--code", "bad")
	if err == nil {
		t.Fatal("期望 EXECUTION_ERROR 返回 error")
	}
	if !strings.Contains(err.Error(), "EDA API 执行错误") {
		t.Errorf("err=%q 应含「EDA API 执行错误」", err.Error())
	}
}

// TestCallEnvelopeFalse 验证信封 ok=false 带 error.code 时的可读错误。
func TestCallEnvelopeFalse(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"open": {stdout: `{"ok":false,"error":{"code":"DOCUMENT_NOT_ACTIVE","message":"activate the page first"}}`},
	}, &got)}

	_, err := c.call(context.Background(), "open", "--path", "a.eprj2")
	if err == nil {
		t.Fatal("期望 ok=false 返回 error")
	}
	if !strings.Contains(err.Error(), "DOCUMENT_NOT_ACTIVE") {
		t.Errorf("err=%q 应含错误码 DOCUMENT_NOT_ACTIVE", err.Error())
	}
}

// TestLocateEnv 验证环境变量显式指向有效文件时直接采用（用户已消歧）。
func TestLocateEnv(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "lceda-pro.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvPath, exe)

	c, err := Locate()
	if err != nil {
		t.Fatalf("Locate 出错: %v", err)
	}
	if c.Path() != filepath.Clean(exe) {
		t.Errorf("Path=%q want %q", c.Path(), filepath.Clean(exe))
	}
	if c.Distribution() != "lceda-pro" {
		t.Errorf("Distribution=%q want lceda-pro", c.Distribution())
	}
}

// TestLocateEnvInvalidFallsBack 验证 env 指向不存在路径时不直接失败（会继续自动探测）；
// 在无 EDA 的干净环境下最终返回带环境变量的可读错误，而非 panic。
func TestLocateEnvInvalidFallsBack(t *testing.T) {
	t.Setenv(EnvPath, filepath.Join(t.TempDir(), "definitely-missing.exe"))
	c, err := Locate()
	if err != nil {
		// 干净机器：自动探测也可能找不到，错误信息应引导用户设置 env。
		if !strings.Contains(err.Error(), EnvPath) {
			t.Errorf("err=%q 应引导设置 %s", err.Error(), EnvPath)
		}
		return
	}
	// 若本机确实装了 EDA，则回退探测成功，Client 应可用。
	if c.Path() == "" {
		t.Error("Locate 返回空路径")
	}
}

// argAfter 返回 argv 中 flag 的下一个值（不存在回空）。
func argAfter(argv []string, flag string) string {
	for i := 0; i < len(argv)-1; i++ {
		if argv[i] == flag {
			return argv[i+1]
		}
	}
	return ""
}

func hasArg(argv []string, flag string) bool {
	for _, a := range argv {
		if a == flag {
			return true
		}
	}
	return false
}

func TestBuildInvokeArgs(t *testing.T) {
	argv := buildInvokeArgs("sess-1", 30000)
	want := []string{"invoke", "--session", "sess-1", "--timeout", "30000"}
	if strings.Join(argv, " ") != strings.Join(want, " ") {
		t.Errorf("buildInvokeArgs=%v want %v", argv, want)
	}
}

func TestClampInvokeTimeout(t *testing.T) {
	if got := clampInvokeTimeout(0); got != DefaultInvokeTimeoutMS {
		t.Errorf("clamp(0)=%d want default %d", got, DefaultInvokeTimeoutMS)
	}
	if got := clampInvokeTimeout(-5); got != DefaultInvokeTimeoutMS {
		t.Errorf("clamp(-5)=%d want default", got)
	}
	if got := clampInvokeTimeout(MaxInvokeTimeoutMS + 1); got != MaxInvokeTimeoutMS {
		t.Errorf("clamp(over)=%d want max %d", got, MaxInvokeTimeoutMS)
	}
	if got := clampInvokeTimeout(1234); got != 1234 {
		t.Errorf("clamp(1234)=%d want 1234", got)
	}
}

func TestInvokeRejectsEmptyArgs(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{}, &got)}
	if _, err := c.Invoke(context.Background(), "", "return 1"); err == nil || !strings.Contains(err.Error(), "sessionID") {
		t.Errorf("空 sessionID 应报错，实得 %v", err)
	}
	if _, err := c.Invoke(context.Background(), "s1", "   "); err == nil || !strings.Contains(err.Error(), "代码为空") {
		t.Errorf("空代码应报错，实得 %v", err)
	}
	if len(got) != 0 {
		t.Errorf("护栏拦截时不应起进程，实得调用 %v", got)
	}
}

func TestInvokeSmallCodeInline(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"sum":2}}`},
	}, &got)}
	v, err := c.Invoke(context.Background(), "sess-9", "return {sum:1+1}")
	if err != nil {
		t.Fatalf("Invoke 出错: %v", err)
	}
	if !strings.Contains(string(v), `"sum":2`) {
		t.Errorf("value=%s 应含 sum:2", v)
	}
	argv := got[0]
	if argAfter(argv, "--session") != "sess-9" {
		t.Errorf("--session=%q", argAfter(argv, "--session"))
	}
	if argAfter(argv, "--timeout") != "30000" {
		t.Errorf("--timeout=%q want 30000", argAfter(argv, "--timeout"))
	}
	if argAfter(argv, "--code") != "return {sum:1+1}" {
		t.Errorf("--code 未内联: %q", argAfter(argv, "--code"))
	}
	if hasArg(argv, "--code-file") {
		t.Error("小代码不应走 --code-file")
	}
}

func TestInvokeArgsValidation(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":true}`},
	}, &got)}
	// 非对象 → 拒
	if _, err := c.InvokeWithArgs(context.Background(), "s", "return 1", json.RawMessage(`[1,2]`), 0); err == nil || !strings.Contains(err.Error(), "JSON 对象") {
		t.Errorf("--args 非对象应拒，实得 %v", err)
	}
	// 非法 JSON → 拒
	if _, err := c.InvokeWithArgs(context.Background(), "s", "return 1", json.RawMessage(`{bad`), 0); err == nil || !strings.Contains(err.Error(), "合法 JSON") {
		t.Errorf("--args 非法 JSON 应拒，实得 %v", err)
	}
	// 对象 → 透传
	if _, err := c.InvokeWithArgs(context.Background(), "s", "return 1", json.RawMessage(`{"ccodes":["C1"]}`), 0); err != nil {
		t.Fatalf("--args 对象应通过: %v", err)
	}
	last := got[len(got)-1]
	if argAfter(last, "--args") != `{"ccodes":["C1"]}` {
		t.Errorf("--args 未原样透传: %q", argAfter(last, "--args"))
	}
}

// TestInvokeLargeCodeToFile 验证超阈值代码自动走 --code-file，且临时文件用完即删。
func TestInvokeLargeCodeToFile(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":"big"}`},
	}, &got)}
	big := strings.Repeat("a", codeInlineMax+1)
	if _, err := c.Invoke(context.Background(), "s", big); err != nil {
		t.Fatalf("大代码 Invoke 出错: %v", err)
	}
	argv := got[0]
	if hasArg(argv, "--code") {
		t.Error("大代码不应走 --code 内联")
	}
	path := argAfter(argv, "--code-file")
	if path == "" {
		t.Fatal("应走 --code-file，实得无该参数")
	}
	if _, err := os.Stat(filepath.FromSlash(path)); !os.IsNotExist(err) {
		t.Errorf("临时文件应已清理，实存 %v", err)
	}
}

func TestInvokeInto(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"sum":2,"ver":"4.1.105"}}`},
	}, &got)}
	var res struct {
		Sum int    `json:"sum"`
		Ver string `json:"ver"`
	}
	if err := c.InvokeInto(context.Background(), "s", "return {sum:1+1,ver:'x'}", &res); err != nil {
		t.Fatalf("InvokeInto 出错: %v", err)
	}
	if res.Sum != 2 || res.Ver != "4.1.105" {
		t.Errorf("res=%+v 反序列化不符", res)
	}
}

func TestSessionsParse(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"session": {stdout: `{"ok":true,"value":[{"sessionId":"a","status":"alive","origin":"user","headless":false}]}`},
	}, &got)}
	ss, err := c.Sessions(context.Background())
	if err != nil {
		t.Fatalf("Sessions 出错: %v", err)
	}
	if len(ss) != 1 || ss[0].SessionID != "a" || ss[0].Origin != "user" || ss[0].Status != "alive" {
		t.Errorf("Sessions=%+v 解析不符", ss)
	}
}
