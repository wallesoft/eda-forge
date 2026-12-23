package ensureopen

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// fr 造一个假 Runner：session list 回 sessionsJSON，open 回 openValue；把每次调用记进 calls。
func fr(sessionsJSON, openValue string, calls *[][]string) edacli.Runner {
	return func(_ context.Context, exe string, args ...string) (string, string, error) {
		*calls = append(*calls, append([]string{exe}, args...))
		if len(args) == 0 {
			return "", "", errors.New("no args")
		}
		switch args[0] {
		case "session":
			return `{"ok":true,"value":` + sessionsJSON + `}`, "", nil
		case "open":
			if openValue == "" {
				return "", "", errors.New("unexpected open")
			}
			return `{"ok":true,"value":` + openValue + `}`, "", nil
		}
		return "", "", errors.New("unexpected call: " + strings.Join(args, " "))
	}
}

func calledCmds(calls [][]string) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		if len(c) > 1 {
			out = append(out, c[1])
		}
	}
	return out
}

func hasCmd(calls [][]string, cmd string) bool {
	for _, c := range calls {
		if len(c) > 1 && c[1] == cmd {
			return true
		}
	}
	return false
}

// TestResolveSessionReusesUserGUI 验证空路径复用 origin=user 的存活会话、不触发 open。
func TestResolveSessionReusesUserGUI(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", fr(
		`[{"sessionId":"U1","status":"alive","origin":"user","path":null},{"sessionId":"C1","status":"alive","origin":"cli","path":"D:/x/a.eprj2"}]`,
		"", &calls)))
	sid, err := m.ResolveSession(context.Background(), "")
	if err != nil {
		t.Fatalf("应复用用户会话: %v", err)
	}
	if sid != "U1" {
		t.Errorf("sid=%q want U1", sid)
	}
	if hasCmd(calls, "open") {
		t.Errorf("只读模式不应 open，calls=%v", calledCmds(calls))
	}
}

// TestResolveSessionByPathReuses 验证指定工程路径命中存活会话时复用、不重复 open。
func TestResolveSessionByPathReuses(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "a.eprj2")
	if err := os.WriteFile(proj, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionsJSON := `[{"sessionId":"C1","status":"alive","origin":"cli","path":"` +
		filepath.ToSlash(proj) + `"}]`
	var calls [][]string
	m := New(edacli.NewClient("x", fr(sessionsJSON, "", &calls)))
	sid, err := m.ResolveSession(context.Background(), proj)
	if err != nil {
		t.Fatalf("应按路径复用: %v", err)
	}
	if sid != "C1" {
		t.Errorf("sid=%q want C1", sid)
	}
	if hasCmd(calls, "open") {
		t.Errorf("命中会话不应再 open，calls=%v", calledCmds(calls))
	}
}

// TestResolveSessionOpensNewWhenNoMatch 验证指定工程无存活会话时走 open 新建。
func TestResolveSessionOpensNewWhenNoMatch(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "b.eprj2")
	if err := os.WriteFile(proj, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	m := New(edacli.NewClient("x", fr(`[]`, `{"sessionId":"NEW1","path":"D:/x/b.eprj2"}`, &calls)))
	sid, err := m.ResolveSession(context.Background(), proj)
	if err != nil {
		t.Fatalf("应 open 新会话: %v", err)
	}
	if sid != "NEW1" {
		t.Errorf("sid=%q want NEW1", sid)
	}
	if !hasCmd(calls, "open") {
		t.Errorf("应触发 open，calls=%v", calledCmds(calls))
	}
	// open 应带 --path。
	var openArgs []string
	for _, c := range calls {
		if len(c) > 1 && c[1] == "open" {
			openArgs = c
		}
	}
	if !hasArgStr(openArgs, "--path") {
		t.Errorf("open 应带 --path: %v", openArgs)
	}
}

// TestResolveSessionEmptyNoGUIErrors 验证空路径但无存活用户会话时报可读错、不 open。
func TestResolveSessionEmptyNoGUIErrors(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", fr(
		`[{"sessionId":"C1","status":"closed","origin":"cli","path":"D:/x/a.eprj2"}]`,
		`{"sessionId":"NOPE"}`, &calls)))
	_, err := m.ResolveSession(context.Background(), "")
	if err == nil {
		t.Fatal("无存活用户会话应报错")
	}
	if !strings.Contains(err.Error(), "没有打开的工程") {
		t.Errorf("错误应可读引导: %v", err)
	}
	if hasCmd(calls, "open") {
		t.Errorf("只读模式失败也不应 open")
	}
}

// TestResolveSessionPathNotExists 验证不存在的工程路径在枚举会话前即报错、零进程调用。
func TestResolveSessionPathNotExists(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", fr(`[]`, `{"sessionId":"X"}`, &calls)))
	_, err := m.ResolveSession(context.Background(), filepath.Join(t.TempDir(), "missing.eprj2"))
	if err == nil {
		t.Fatal("不存在路径应报错")
	}
	if len(calls) != 0 {
		t.Errorf("应先于起进程拦截，calls=%v", calledCmds(calls))
	}
}

func hasArgStr(argv []string, flag string) bool {
	for _, a := range argv {
		if a == flag {
			return true
		}
	}
	return false
}

// frInvoke 造返回就绪态序列的假 Runner：每次 invoke 依 states 顺序回一个态（越界取末位）。
func frInvoke(states []string, calls *[][]string) edacli.Runner {
	n := 0
	return func(_ context.Context, exe string, args ...string) (string, string, error) {
		*calls = append(*calls, append([]string{exe}, args...))
		if len(args) == 0 || args[0] != "invoke" {
			return "", "", errors.New("unexpected: " + strings.Join(args, " "))
		}
		s := states[len(states)-1]
		if n < len(states) {
			s = states[n]
		}
		n++
		return `{"ok":true,"value":"` + s + `"}`, "", nil
	}
}

// TestWaitReadyPollsToReady 验证 notLoaded→loading→ready 序列轮询到 ready 后返回。
func TestWaitReadyPollsToReady(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frInvoke([]string{"notLoaded", "loading", "ready"}, &calls)))
	m.pollInterval = time.Millisecond
	m.readyBudget = 2 * time.Second
	if err := m.WaitReady(context.Background(), "S1"); err != nil {
		t.Fatalf("应轮询到 ready: %v", err)
	}
	if len(calls) < 3 {
		t.Errorf("应按序列轮询 ≥3 次，calls=%d", len(calls))
	}
}

// TestWaitReadyImmediate 验证已 ready 时单次 invoke 即返回，且探针的是 getReadyState。
func TestWaitReadyImmediate(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frInvoke([]string{"ready"}, &calls)))
	m.pollInterval = time.Millisecond
	m.readyBudget = 2 * time.Second
	if err := m.WaitReady(context.Background(), "S1"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("已 ready 应只调一次，calls=%d", len(calls))
	}
	if joined := strings.Join(calls[0], " "); !strings.Contains(joined, "getReadyState") {
		t.Errorf("应探针 getReadyState: %s", joined)
	}
}

// TestWaitReadyTimeout 验证始终未就绪时按预算超时回可读错。
func TestWaitReadyTimeout(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frInvoke([]string{"loading"}, &calls)))
	m.pollInterval = time.Millisecond
	m.readyBudget = 50 * time.Millisecond
	err := m.WaitReady(context.Background(), "S1")
	if err == nil {
		t.Fatal("未就绪应超时报错")
	}
	if !strings.Contains(err.Error(), "超时") {
		t.Errorf("错误应含超时: %v", err)
	}
}

// TestWaitReadyEmptySessionGuard 验证空 sessionId 前置拦截、不起进程。
func TestWaitReadyEmptySessionGuard(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frInvoke([]string{"ready"}, &calls)))
	if err := m.WaitReady(context.Background(), ""); err == nil {
		t.Fatal("空 sessionId 应报错")
	}
	if len(calls) != 0 {
		t.Errorf("应前置拦截不起进程，calls=%d", len(calls))
	}
}

// TestWaitReadyInvokeError 验证 EXECUTION_ERROR 首次失败即包装上抛、不重试轮询。
func TestWaitReadyInvokeError(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, exe string, args ...string) (string, string, error) {
		calls = append(calls, append([]string{exe}, args...))
		return "EXECUTION_ERROR: no such api", "", nil
	}
	m := New(edacli.NewClient("x", run))
	m.pollInterval = time.Millisecond
	m.readyBudget = time.Second
	err := m.WaitReady(context.Background(), "S1")
	if err == nil || !strings.Contains(err.Error(), "读取就绪状态失败") {
		t.Errorf("invoke 错误应包装上抛: %v", err)
	}
	if len(calls) != 1 {
		t.Errorf("首次 invoke 失败即返回，calls=%d", len(calls))
	}
}
