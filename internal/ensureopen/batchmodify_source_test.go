package ensureopen

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// wFake 假 CLI：喂 BatchModifySource 全链（session + getReadyState + 身份枚举 +
// 一次批量修改 invoke），捕获批量修改的 --code/--args 供注入面与免激活断言。
type wFake struct {
	schematics string // 身份 invoke 回 value（单页，免 pageName 即定）
	modifyVal  string // 批量修改 invoke 回 value
	calls      [][]string
	modifyCode string // 捕获批量修改的 --code
	modifyArgs string // 捕获批量修改的 --args
}

func (f *wFake) run(_ context.Context, _ string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{}, args...))
	if len(args) == 0 {
		return "", "", errNoArgs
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
			return `{"ok":true,"value":` + f.schematics + `}`, "", nil
		case strings.Contains(code, "sch_SourcePrimitiveComponent"):
			f.modifyCode = code
			f.modifyArgs = argAfter(args, "--args")
			return `{"ok":true,"value":` + f.modifyVal + `}`, "", nil
		default:
			return "", "", errUnexpected(code)
		}
	default:
		return "", "", errUnexpected(strings.Join(args, " "))
	}
}

const singlePageSchematics = `{"projectId":"P9","schematics":[{"name":"Main","board":"B1","pages":["Page1"]}]}`

var errNoArgs = errors.New("no args")

func errUnexpected(s string) error { return errors.New("unexpected call: " + s) }

// noActivateStr 断言所有调用里均无图页激活类 API（openDocument / waitForDocumentReady）。
func noActivateStr(t *testing.T, calls [][]string) {
	t.Helper()
	for _, c := range calls {
		joined := strings.Join(c, " ")
		if strings.Contains(joined, "openDocument") || strings.Contains(joined, "waitForDocumentReady") {
			t.Fatalf("Source 写路径不应激活图页，却调用了: %s", joined)
		}
	}
}

func snippet(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

func TestBatchModifySourceWiring(t *testing.T) {
	f := &wFake{
		schematics: singlePageSchematics,
		modifyVal: `{"results":[` +
			`{"designator":"R1","prop":"Value","newValue":"10k","ok":true,"verified":true,"readback":"10k"},` +
			`{"designator":"R2","prop":"Value","newValue":"BAD","ok":false,"verified":false,"error":"找不到器件"}` +
			`],"total":2,"modified":1,"failed":1,"path":"source"}`,
	}
	m := New(edacli.NewClient("x", f.run))

	ops := []ModifyOp{
		{Designator: "R1", Prop: "Value", NewValue: "10k"},
		{Designator: "R2", Prop: "Value", NewValue: "BAD"},
	}
	out, err := m.BatchModifySource(context.Background(), "", "", ops)
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}

	// 聚合结果解析 + Path 归一。
	if out.Path != "source" {
		t.Errorf("Path=%q want source", out.Path)
	}
	if out.Total != 2 || out.Modified != 1 || out.Failed != 1 {
		t.Errorf("counts=%d/%d/%d want 2/1/1", out.Total, out.Modified, out.Failed)
	}
	if len(out.Results) != 2 {
		t.Fatalf("results len=%d want 2", len(out.Results))
	}
	// 同源回读校验契约：verified 字段正确解析（写后 get 读到新值 → true）。
	if !out.Results[0].Verified || out.Results[0].Readback != "10k" {
		t.Errorf("R1 verified=%v readback=%v want true/10k", out.Results[0].Verified, out.Results[0].Readback)
	}
	if out.Results[1].OK || out.Results[1].Error == "" {
		t.Errorf("R2 应为失败且带 error，得 ok=%v err=%q", out.Results[1].OK, out.Results[1].Error)
	}

	// 免激活：链路里绝不出现 openDocument / waitForDocumentReady。
	noActivateStr(t, f.calls)

	// ops 走 --args 通道（不进 --code）：newValue 只应出现在 --args。
	if !strings.Contains(f.modifyArgs, "10k") || !strings.Contains(f.modifyArgs, "designator") {
		t.Errorf("--args=%q 应含 ops 的 designator/newValue", f.modifyArgs)
	}
	if strings.Contains(f.modifyCode, "10k") || strings.Contains(f.modifyCode, "BAD") {
		t.Errorf("--code 不应内联用户 newValue，得: %q", snippet(f.modifyCode))
	}
	// 身份三元组经 %q 注入 --code。
	if !strings.Contains(f.modifyCode, "P9") || !strings.Contains(f.modifyCode, "Main") || !strings.Contains(f.modifyCode, "Page1") {
		t.Errorf("--code 应含注入的身份三元组，得: %q", snippet(f.modifyCode))
	}
}

func TestBatchModifySourceEmptyOps(t *testing.T) {
	f := &wFake{schematics: singlePageSchematics}
	m := New(edacli.NewClient("x", f.run))
	_, err := m.BatchModifySource(context.Background(), "", "", nil)
	if err == nil || !strings.Contains(err.Error(), "至少一个操作") {
		t.Fatalf("err=%v 应含「至少一个操作」", err)
	}
	// 空 ops 前置拦截，不起任何进程。
	if len(f.calls) != 0 {
		t.Errorf("空 ops 不应起进程，calls=%d", len(f.calls))
	}
}

func TestBatchModifySourceIdentityFailsFirst(t *testing.T) {
	// 身份枚举回空工程 → 在批量修改之前就失败，modify invoke 一次不发。
	f := &wFake{schematics: `{"projectId":"P9","schematics":[]}`}
	m := New(edacli.NewClient("x", f.run))
	_, err := m.BatchModifySource(context.Background(), "", "", []ModifyOp{{Designator: "R1", Prop: "Value", NewValue: "x"}})
	if err == nil || !strings.Contains(err.Error(), "没有可用的原理图源数据") {
		t.Fatalf("err=%v 应含身份解析失败文案", err)
	}
	if f.modifyCode != "" {
		t.Error("身份失败后不应发批量修改 invoke")
	}
}
