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

// argVal 取 --flag 后的值（单测断言入参形状）。
func argVal(args []string, flag string) string {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

// frPages 造一个按 --code 内容分派的假 Runner：枚举页/激活/就绪探针分别可控。
func frPages(listJSON string, openOK, waitOK bool, calls *[][]string) edacli.Runner {
	return func(_ context.Context, exe string, args ...string) (string, string, error) {
		*calls = append(*calls, append([]string{exe}, args...))
		code := argVal(args, "--code")
		switch {
		case strings.Contains(code, "getAllSchematicPagesInfo"):
			return `{"ok":true,"value":` + listJSON + `}`, "", nil
		case strings.Contains(code, "openDocument"):
			if openOK {
				return `{"ok":true,"value":"u1@h"}`, "", nil
			}
			return "EXECUTION_ERROR: DOCUMENT_NOT_ACTIVE", "", nil
		case strings.Contains(code, "waitForDocumentReady"):
			if waitOK {
				return `{"ok":true,"value":true}`, "", nil
			}
			return "EXECUTION_ERROR: timeout", "", nil
		}
		return "", "", errors.New("unexpected: " + strings.Join(args, " "))
	}
}

func indexOfCmdContains(calls [][]string, sub string) int {
	for i, c := range calls {
		if strings.Contains(argVal(c, "--code"), sub) {
			return i
		}
	}
	return -1
}

// TestListPagesParses 验证枚举图页解析与探针。
func TestListPagesParses(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPages(
		`[{"uuid":"u1@h","name":"Page1"},{"uuid":"u2@h","name":"Page2"}]`, true, true, &calls)))
	pages, err := m.ListPages(context.Background(), "S1")
	if err != nil {
		t.Fatalf("应解析图页: %v", err)
	}
	if len(pages) != 2 || pages[0].Name != "Page1" {
		t.Errorf("pages=%+v", pages)
	}
	if !strings.Contains(argVal(calls[0], "--code"), "getAllSchematicPagesInfo") {
		t.Errorf("应探针 getAllSchematicPagesInfo: %v", calls[0])
	}
}

// TestListPagesEmptySessionGuard 验证空 sessionId 前置拦截。
func TestListPagesEmptySessionGuard(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPages(`[]`, true, true, &calls)))
	if _, err := m.ListPages(context.Background(), ""); err == nil {
		t.Fatal("空 sessionId 应报错")
	}
	if len(calls) != 0 {
		t.Errorf("应前置拦截不起进程，calls=%d", len(calls))
	}
}

// TestActivatePagePassesUUIDViaArgsNoInjection 验证 uuid 走 --args 通道而非拼进 --code。
func TestActivatePagePassesUUIDViaArgsNoInjection(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPages(`[]`, true, true, &calls)))
	dangerous := "x';alert(" // 含单引号/分号，若拼进 JS 字面量会越界
	if err := m.ActivatePage(context.Background(), "S1", dangerous); err != nil {
		t.Fatalf("激活应成功: %v", err)
	}
	i := indexOfCmdContains(calls, "openDocument")
	if i < 0 {
		t.Fatal("应调 openDocument")
	}
	argsJSON := argVal(calls[i], "--args")
	code := argVal(calls[i], "--code")
	if !strings.Contains(argsJSON, "x';alert") {
		t.Errorf("uuid 应经 --args 传递: %s", argsJSON)
	}
	if strings.Contains(code, "alert") {
		t.Errorf("uuid 不应被拼进 --code: %s", code)
	}
	// open 后应尽力探一次 waitForDocumentReady。
	if indexOfCmdContains(calls, "waitForDocumentReady") < 0 {
		t.Errorf("激活后应探一次 waitForDocumentReady")
	}
}

// TestActivatePageWaitHangsDegrades 验证 waitForDocumentReady 挂起/失败时 ActivatePage 仍放行。
func TestActivatePageWaitHangsDegrades(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPages(`[]`, true, false, &calls)))
	if err := m.ActivatePage(context.Background(), "S1", "u1@h"); err != nil {
		t.Fatalf("wait 挂起应降级不阻断: %v", err)
	}
	wi := indexOfCmdContains(calls, "waitForDocumentReady")
	if wi < 0 {
		t.Fatal("应探 waitForDocumentReady")
	}
	if got := argVal(calls[wi], "--timeout"); got != "5000" {
		t.Errorf("waitForDocumentReady 应给 5s 短预算，got %s", got)
	}
}

// TestActivatePageOpenDocumentErrorStops 验证 openDocument 失败即上抛、不空跑 waitForDocumentReady。
func TestActivatePageOpenDocumentErrorStops(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPages(`[]`, false, true, &calls)))
	err := m.ActivatePage(context.Background(), "S1", "u1@h")
	if err == nil || !strings.Contains(err.Error(), "激活图页失败") {
		t.Fatalf("openDocument 失败应上抛: %v", err)
	}
	if indexOfCmdContains(calls, "waitForDocumentReady") >= 0 {
		t.Errorf("激活失败不应再跑 waitForDocumentReady")
	}
}

// TestActivatePageEmptyGuards 验证空 uuid / 空 sessionId 前置拦截、零进程调用。
func TestActivatePageEmptyGuards(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPages(`[]`, true, true, &calls)))
	if err := m.ActivatePage(context.Background(), "S1", ""); err == nil {
		t.Fatal("空 uuid 应报错")
	}
	if err := m.ActivatePage(context.Background(), "", "u1@h"); err == nil {
		t.Fatal("空 sessionId 应报错")
	}
	if len(calls) != 0 {
		t.Errorf("均应前置拦截，calls=%d", len(calls))
	}
}

// frPagesSeq 让 getAllSchematicPagesInfo 依 lists 顺序应答（越界取末位），模拟清单晚到水合。
func frPagesSeq(lists []string, calls *[][]string) edacli.Runner {
	n := 0
	return func(_ context.Context, exe string, args ...string) (string, string, error) {
		*calls = append(*calls, append([]string{exe}, args...))
		if !strings.Contains(argVal(args, "--code"), "getAllSchematicPagesInfo") {
			return "", "", errors.New("unexpected: " + strings.Join(args, " "))
		}
		s := lists[len(lists)-1]
		if n < len(lists) {
			s = lists[n]
		}
		n++
		return `{"ok":true,"value":` + s + `}`, "", nil
	}
}

// TestWaitPagesPollsUntilHydrated 验证前两轮空、第三轮非空时轮询到水合后返回。
func TestWaitPagesPollsUntilHydrated(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPagesSeq([]string{`[]`, `[]`, `[{"uuid":"u1@h","name":"P1"}]`}, &calls)))
	m.pollInterval = time.Millisecond
	m.readyBudget = 2 * time.Second
	pages, err := m.WaitPages(context.Background(), "S1")
	if err != nil {
		t.Fatalf("应轮询到水合: %v", err)
	}
	if len(pages) != 1 || pages[0].Name != "P1" {
		t.Errorf("pages=%+v", pages)
	}
	if len(calls) < 3 {
		t.Errorf("应至少轮询 3 次，calls=%d", len(calls))
	}
}

// TestWaitPagesImmediate 验证首轮即非空时只调一次。
func TestWaitPagesImmediate(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPagesSeq([]string{`[{"uuid":"u1@h","name":"P1"}]`}, &calls)))
	m.pollInterval = time.Millisecond
	m.readyBudget = 2 * time.Second
	if _, err := m.WaitPages(context.Background(), "S1"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Errorf("已水合应只调一次，calls=%d", len(calls))
	}
}

// TestWaitPagesEmptyAfterBudget 验证始终空枚举时按预算才定论「无图页」，非首空即误判。
func TestWaitPagesEmptyAfterBudget(t *testing.T) {
	var calls [][]string
	m := New(edacli.NewClient("x", frPagesSeq([]string{`[]`}, &calls)))
	m.pollInterval = time.Millisecond
	m.readyBudget = 50 * time.Millisecond
	_, err := m.WaitPages(context.Background(), "S1")
	if err == nil || !strings.Contains(err.Error(), "没有原理图图页") {
		t.Fatalf("预算耗尽应定论无图页: %v", err)
	}
	if len(calls) < 2 {
		t.Errorf("应轮询多次再定论而非首空即判，calls=%d", len(calls))
	}
}

// TestWaitPagesPropagatesError 验证 ListPages 报错立即上抛、不空转轮询。
func TestWaitPagesPropagatesError(t *testing.T) {
	var calls [][]string
	run := func(_ context.Context, exe string, args ...string) (string, string, error) {
		calls = append(calls, append([]string{exe}, args...))
		return "EXECUTION_ERROR: boom", "", nil
	}
	m := New(edacli.NewClient("x", run))
	m.pollInterval = time.Millisecond
	m.readyBudget = 2 * time.Second
	_, err := m.WaitPages(context.Background(), "S1")
	if err == nil || !strings.Contains(err.Error(), "枚举图页失败") {
		t.Errorf("应包装 ListPages 错上抛: %v", err)
	}
	if len(calls) != 1 {
		t.Errorf("首次错误即返回不空转，calls=%d", len(calls))
	}
}
