package edacli

import (
	"context"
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
