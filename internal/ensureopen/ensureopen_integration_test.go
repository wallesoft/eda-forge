package ensureopen

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// fullFake 是一台覆盖完整仪式链调用序列的假 CLI：session list / open / invoke（按 --code
// 分派 getReadyState / getAllSchematicPagesInfo / getAllSchematicsInfo / getCurrentSchematicPageInfo
// / openDocument / waitForDocumentReady）。务必喂一条 origin=user 的存活会话，否则 ResolveSession
// 空路径分支会在底座处直接失败（假桩漏喂前置闸 = 伪功能缺陷）。
type fullFake struct {
	sessions   string
	readySeq   []string // getReadyState 依序应答；"ERR:" 前缀 = 回 EXECUTION_ERROR
	pages      string   // getAllSchematicPagesInfo 的 value JSON
	schematics string   // getAllSchematicsInfo 的 value JSON；""=回错，令 annotateBoards 静默跳过
	current    string   // getCurrentSchematicPageInfo 的 value；""=回 null（探不到当前页）
	openOK     bool
	waitOK     bool
	calls      [][]string
	readyN     int
}

func (f *fullFake) run(_ context.Context, exe string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{exe}, args...))
	if len(args) == 0 {
		return "", "", errors.New("no args")
	}
	switch args[0] {
	case "session":
		return `{"ok":true,"value":` + f.sessions + `}`, "", nil
	case "open":
		return `{"ok":true,"value":{"sessionId":"NEW"}}`, "", nil
	case "invoke":
		code := argVal(args, "--code")
		switch {
		case strings.Contains(code, "getReadyState"):
			s := f.readySeq[len(f.readySeq)-1]
			if f.readyN < len(f.readySeq) {
				s = f.readySeq[f.readyN]
			}
			f.readyN++
			if strings.HasPrefix(s, "ERR:") {
				return "EXECUTION_ERROR: " + strings.TrimPrefix(s, "ERR:"), "", nil
			}
			return `{"ok":true,"value":"` + s + `"}`, "", nil
		case strings.Contains(code, "getAllSchematicPagesInfo"):
			return `{"ok":true,"value":` + f.pages + `}`, "", nil
		case strings.Contains(code, "getAllSchematicsInfo"):
			if f.schematics == "" {
				return "EXECUTION_ERROR: beta api unavailable", "", nil
			}
			return `{"ok":true,"value":` + f.schematics + `}`, "", nil
		case strings.Contains(code, "getCurrentSchematicPageInfo"):
			v := f.current
			if v == "" {
				v = "null"
			}
			return `{"ok":true,"value":` + v + `}`, "", nil
		case strings.Contains(code, "openDocument"):
			if f.openOK {
				return `{"ok":true,"value":"doc"}`, "", nil
			}
			return "EXECUTION_ERROR: DOCUMENT_NOT_ACTIVE", "", nil
		case strings.Contains(code, "waitForDocumentReady"):
			if f.waitOK {
				return `{"ok":true,"value":true}`, "", nil
			}
			return "EXECUTION_ERROR: timeout", "", nil
		}
	}
	return "", "", errors.New("unexpected: " + strings.Join(args, " "))
}

const userSessions = `[{"sessionId":"U1","status":"alive","origin":"user","path":null}]`

func TestEnsureOpenHappySinglePage(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	session, page, pages, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("单页仪式链应贯通: %v", err)
	}
	if session != "U1" || page.UUID != "u1@h" || len(pages) != 1 {
		t.Errorf("session=%q page=%+v pages=%d", session, page, len(pages))
	}
	// 时序：就绪 → 枚举 → 激活。
	iReady := indexOfCmdContains(f.calls, "getReadyState")
	iPages := indexOfCmdContains(f.calls, "getAllSchematicPagesInfo")
	iOpen := indexOfCmdContains(f.calls, "openDocument")
	if !(iReady >= 0 && iReady < iPages && iPages < iOpen) {
		t.Errorf("调用时序应为 ready→pages→open，got ready=%d pages=%d open=%d", iReady, iPages, iOpen)
	}
}

func TestEnsureOpenReusesUserSessionNoOpen(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	if _, _, _, err := m.EnsureOpen(context.Background(), "", ""); err != nil {
		t.Fatal(err)
	}
	if hasCmd(f.calls, "open") {
		t.Errorf("空路径复用用户 GUI 会话，不应 open")
	}
}

func TestEnsureOpenSelectByName(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, page, _, err := m.EnsureOpen(context.Background(), "", "P2")
	if err != nil {
		t.Fatalf("按名应命中: %v", err)
	}
	if page.UUID != "u2@h" {
		t.Errorf("page=%+v want u2@h", page)
	}
	// openDocument 应把选中的 uuid 经 --args 传入。
	iOpen := indexOfCmdContains(f.calls, "openDocument")
	if iOpen < 0 || !strings.Contains(argVal(f.calls[iOpen], "--args"), "u2@h") {
		t.Errorf("openDocument --args 应含选中 uuid: %+v", f.calls[iOpen])
	}
}

func TestEnsureOpenByNameNotFound(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, _, pages, err := m.EnsureOpen(context.Background(), "", "nope")
	if err == nil || !strings.Contains(err.Error(), "找不到图页") {
		t.Fatalf("指定名无命中应报错: %v", err)
	}
	if len(pages) != 2 {
		t.Errorf("应回候选清单，pages=%d", len(pages))
	}
	if indexOfCmdContains(f.calls, "openDocument") >= 0 {
		t.Errorf("选页未定不应激活")
	}
}

func TestEnsureOpenAmbiguousMultiPage(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		current:  "", // 探不到当前页
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, _, _, err := m.EnsureOpen(context.Background(), "", "")
	var sel *NeedPageSelectionError
	if !errors.As(err, &sel) {
		t.Fatalf("多页定不下来应回反问信号: %v", err)
	}
	if sel.Reason != "ambiguous" || len(sel.Pages) != 2 {
		t.Errorf("sel=%+v", sel)
	}
	if strings.Contains(strings.ToLower(err.Error()), "session") {
		t.Errorf("反问文案不应含 session 关键词（会误触重试）: %v", err)
	}
}

func TestEnsureOpenDuplicateByName(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P"},{"uuid":"u2@h","name":"P"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, _, _, err := m.EnsureOpen(context.Background(), "", "P")
	var sel *NeedPageSelectionError
	if !errors.As(err, &sel) {
		t.Fatalf("重名应回反问信号: %v", err)
	}
	if sel.Reason != "duplicate" || sel.Asked != "P" || len(sel.Pages) != 2 {
		t.Errorf("sel=%+v", sel)
	}
}

func TestEnsureOpenProbeCurrentDefault(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		current:  `{"uuid":"u2@h","name":"P2"}`, // 当前激活页 = u2
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, page, _, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("应选当前激活页: %v", err)
	}
	if page.UUID != "u2@h" {
		t.Errorf("page=%+v want u2@h", page)
	}
}

func TestEnsureOpenStaleSessionRetry(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ERR:SESSION_NOT_FOUND", "ready"}, // 首趟撞死会话，二趟就绪
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	session, page, _, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("死会话应重试一次后成功: %v", err)
	}
	if session != "U1" || page.UUID != "u1@h" {
		t.Errorf("session=%q page=%+v", session, page)
	}
	if f.readyN < 2 {
		t.Errorf("应至少轮询两轮（首失败→重试）readyN=%d", f.readyN)
	}
}

func TestEnsureOpenWaitDegradeStillOk(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: false, // waitForDocumentReady 挂起/失败
	}
	m := New(edacli.NewClient("x", f.run))
	_, page, _, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("wait 挂起应降级放行: %v", err)
	}
	if page.UUID != "u1@h" {
		t.Errorf("page=%+v", page)
	}
	if indexOfCmdContains(f.calls, "waitForDocumentReady") < 0 {
		t.Errorf("激活后应探一次 waitForDocumentReady")
	}
}
