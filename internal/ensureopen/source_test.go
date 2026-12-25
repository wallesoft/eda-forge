package ensureopen

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// idFake 是一台假 CLI：只喂 ResolveSourceIdentity 所需的最小应答面
// （session list + getReadyState + 一次身份枚举 invoke），并把每次调用的完整 argv
// 记进 calls，供「免图页激活」断言（链路里绝不该出现 openDocument）。
type idFake struct {
	value     string // 身份 invoke 回的 value（含 projectId/schematics）；"" → 空工程
	invokeErr string // 非空 → 身份 invoke 回该 EXECUTION_ERROR 裸文本
	calls     [][]string
}

func (f *idFake) run(_ context.Context, _ string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{}, args...))
	if len(args) == 0 {
		return "", "", errors.New("no args")
	}
	switch args[0] {
	case "session":
		return `{"ok":true,"value":[{"sessionId":"s1","status":"alive","origin":"user"}]}`, "", nil
	case "invoke":
		code := argAfter(args, "--code")
		switch {
		case strings.Contains(code, "getReadyState"):
			return `{"ok":true,"value":"ready"}`, "", nil
		case strings.Contains(code, "getCurrentProjectInfo"):
			if f.invokeErr != "" {
				return "EXECUTION_ERROR: " + f.invokeErr, "", nil
			}
			if f.value == "" {
				return `{"ok":true,"value":{"projectId":"","schematics":[]}}`, "", nil
			}
			return `{"ok":true,"value":` + f.value + `}`, "", nil
		default:
			return "", "", errors.New("unexpected invoke code: " + code)
		}
	default:
		return "", "", errors.New("unexpected call: " + strings.Join(args, " "))
	}
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func newIDMgr(f *idFake) *Manager { return New(edacli.NewClient("x", f.run)) }

// noActivate 断言链路未触发任何图页激活类调用（openDocument / waitForDocumentReady）。
func noActivate(t *testing.T, f *idFake) {
	t.Helper()
	for _, c := range f.calls {
		joined := strings.Join(c, " ")
		if strings.Contains(joined, "openDocument") || strings.Contains(joined, "waitForDocumentReady") {
			t.Fatalf("Source 路径不应激活图页，却调用了: %s", joined)
		}
	}
}

// TestResolveSourceIdentitySinglePage 验证唯一页免激活直出三元组。
func TestResolveSourceIdentitySinglePage(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[{"name":"Main","board":"B1","pages":["Page1"]}]}`}
	m := newIDMgr(f)
	sess, id, err := m.ResolveSourceIdentity(context.Background(), "", "")
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if sess != "s1" {
		t.Errorf("session=%q want s1", sess)
	}
	if id.ProjectID != "P9" || id.SchematicName != "Main" || id.PageName != "Page1" {
		t.Errorf("identity=%+v want {P9 Main Page1}", id)
	}
	noActivate(t, f)
}

// TestResolveSourceIdentityByPageName 验证多页里按名精确命中对应原理图/页。
func TestResolveSourceIdentityByPageName(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[{"name":"S1","board":"B1","pages":["A","C"]},{"name":"S2","board":"B2","pages":["D"]}]}`}
	m := newIDMgr(f)
	_, id, err := m.ResolveSourceIdentity(context.Background(), "", "d") // 大小写不敏感
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if id.SchematicName != "S2" || id.PageName != "D" {
		t.Errorf("identity=%+v want Schematic=S2 Page=D", id)
	}
	noActivate(t, f)
}

// TestResolveSourceIdentityNotFound 验证指定名不存在时回「找不到图页」错（带现有名）。
func TestResolveSourceIdentityNotFound(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[{"name":"S1","board":"B1","pages":["A"]}]}`}
	m := newIDMgr(f)
	_, _, err := m.ResolveSourceIdentity(context.Background(), "", "Z")
	if err == nil || !strings.Contains(err.Error(), "找不到图页") {
		t.Fatalf("err=%v 应含「找不到图页」", err)
	}
}

// TestResolveSourceIdentityDuplicate 验证跨原理图同名页且指定该名时回 duplicate 反问信号。
func TestResolveSourceIdentityDuplicate(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[{"name":"S1","board":"B1","pages":["TOP"]},{"name":"S2","board":"B2","pages":["TOP"]}]}`}
	m := newIDMgr(f)
	_, _, err := m.ResolveSourceIdentity(context.Background(), "", "TOP")
	var npe *NeedPageSelectionError
	if !errors.As(err, &npe) {
		t.Fatalf("err=%v want *NeedPageSelectionError", err)
	}
	if npe.Reason != "duplicate" {
		t.Errorf("Reason=%q want duplicate", npe.Reason)
	}
	if len(npe.Pages) != 2 {
		t.Errorf("候选页数=%d want 2", len(npe.Pages))
	}
}

// TestResolveSourceIdentityAmbiguous 验证多页且未指定名时回 ambiguous 反问信号（绝不静默取第一张）。
func TestResolveSourceIdentityAmbiguous(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[{"name":"S1","board":"B1","pages":["A","C"]}]}`}
	m := newIDMgr(f)
	_, _, err := m.ResolveSourceIdentity(context.Background(), "", "")
	var npe *NeedPageSelectionError
	if !errors.As(err, &npe) {
		t.Fatalf("err=%v want *NeedPageSelectionError", err)
	}
	if npe.Reason != "ambiguous" || len(npe.Pages) != 2 {
		t.Errorf("Reason=%q pages=%d want ambiguous/2", npe.Reason, len(npe.Pages))
	}
}

// TestResolveSourceIdentityEmptyProject 验证空工程（无 projectId/无原理图）回可读错。
func TestResolveSourceIdentityEmptyProject(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[]}`}
	m := newIDMgr(f)
	_, _, err := m.ResolveSourceIdentity(context.Background(), "", "")
	if err == nil || !strings.Contains(err.Error(), "没有可用的原理图源数据") {
		t.Fatalf("err=%v 应含「没有可用的原理图源数据」", err)
	}
}

// TestResolveSourceIdentityNoPages 验证有原理图但无图页时回「原理图没有图页」。
func TestResolveSourceIdentityNoPages(t *testing.T) {
	f := &idFake{value: `{"projectId":"P9","schematics":[{"name":"S1","board":"B1","pages":[]}]}`}
	m := newIDMgr(f)
	_, _, err := m.ResolveSourceIdentity(context.Background(), "", "")
	if err == nil || !strings.Contains(err.Error(), "原理图没有图页") {
		t.Fatalf("err=%v 应含「原理图没有图页」", err)
	}
}

// TestResolveSourceIdentityInvokeError 验证身份枚举 invoke 失败时包装上抛可读错。
func TestResolveSourceIdentityInvokeError(t *testing.T) {
	f := &idFake{invokeErr: "dmt_Project.getCurrentProjectInfo is not a function"}
	m := newIDMgr(f)
	_, _, err := m.ResolveSourceIdentity(context.Background(), "", "")
	if err == nil || !strings.Contains(err.Error(), "解析源身份失败") {
		t.Fatalf("err=%v 应含「解析源身份失败」", err)
	}
}
