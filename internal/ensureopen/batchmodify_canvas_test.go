package ensureopen

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// routeFake 假 CLI：一套桩同时喂 BatchModify 的两条路线，靠 docUpdate 切 SourceCapable。
// 分派顺序刻意把最具体的写类 API 放前，避免子串误命中。
type routeFake struct {
	docUpdate   bool // doc api 是否下发 update → 决定 SourceCapable
	pages       string
	identity    string
	sourceVal   string
	canvasVal   string
	calls       [][]string
	modifyCode  string // 捕获 canvas 批量修改 --code
	modifyArgs  string // 捕获 canvas 批量修改 --args
	opened      bool   // 是否激活过图页（openDocument）
	sourceBatch int    // Source 批量修改 invoke 次数
}

func (f *routeFake) run(_ context.Context, _ string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{}, args...))
	if len(args) == 0 {
		return "", "", errNoArgs
	}
	switch args[0] {
	case "session":
		return `{"ok":true,"value":[{"sessionId":"U1","status":"alive","origin":"user","path":null}]}`, "", nil
	case "doc": // SourceCapable 能力闸探测
		if f.docUpdate {
			return `{"ok":true,"value":{"methods":[{"name":"get"},{"name":"update"}]}}`, "", nil
		}
		return `{"ok":true,"value":{"methods":[{"name":"get"}]}}`, "", nil
	case "invoke":
		code := argAfter(args, "--code")
		switch {
		case strings.Contains(code, "sch_SourcePrimitiveComponent"):
			f.sourceBatch++
			return `{"ok":true,"value":` + f.sourceVal + `}`, "", nil
		case strings.Contains(code, "sch_PrimitiveComponent"):
			f.modifyCode = code
			f.modifyArgs = argAfter(args, "--args")
			return `{"ok":true,"value":` + f.canvasVal + `}`, "", nil
		case strings.Contains(code, "getCurrentProjectInfo"): // Source 身份枚举
			return `{"ok":true,"value":` + f.identity + `}`, "", nil
		case strings.Contains(code, "getReadyState"):
			return `{"ok":true,"value":"ready"}`, "", nil
		case strings.Contains(code, "getAllSchematicPagesInfo"): // canvas EnsureOpen 枚举图页
			return `{"ok":true,"value":` + f.pages + `}`, "", nil
		case strings.Contains(code, "getAllSchematicsInfo"): // annotateBoards，回错让其静默跳过
			return "EXECUTION_ERROR: beta api unavailable", "", nil
		case strings.Contains(code, "getCurrentSchematicPageInfo"):
			return `{"ok":true,"value":null}`, "", nil
		case strings.Contains(code, "openDocument"):
			f.opened = true
			return `{"ok":true,"value":"doc"}`, "", nil
		case strings.Contains(code, "waitForDocumentReady"):
			return "EXECUTION_ERROR: timeout", "", nil
		}
	}
	return "", "", errUnexpected(strings.Join(args, " "))
}

var canvasOps = []ModifyOp{{Designator: "R1", Prop: "Value", NewValue: "10k"}}

func newRouteMgr(f *routeFake) *Manager {
	return New(edacli.NewClient("x", f.run))
}

// Source 不支持 → 走 canvas：应激活图页（用 EnsureOpen）、getNetlist 定位、ops 走 --args。
func TestBatchModifyRoutesToCanvasWhenNotCapable(t *testing.T) {
	f := &routeFake{
		docUpdate: false,
		pages:     `[{"uuid":"PG1","name":"Page1"}]`,
		canvasVal: `{"results":[{"designator":"R1","prop":"Value","newValue":"10k","ok":true}],"total":1,"modified":1,"failed":0}`,
	}
	out, err := newRouteMgr(f).BatchModify(context.Background(), "", "", canvasOps)
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if out.Path != "canvas" {
		t.Errorf("Path=%q want canvas", out.Path)
	}
	if out.Total != 1 || out.Modified != 1 {
		t.Errorf("counts=%d/%d want 1/1", out.Total, out.Modified)
	}
	if !f.opened {
		t.Error("canvas 路线应经 EnsureOpen 激活图页（openDocument）")
	}
	if f.sourceBatch != 0 {
		t.Errorf("不该命中 Source 批量修改，sourceBatch=%d", f.sourceBatch)
	}
	if !strings.Contains(f.modifyCode, "getNetlist") || !strings.Contains(f.modifyCode, "sch_PrimitiveComponent") {
		t.Errorf("canvas --code 应含 getNetlist + sch_PrimitiveComponent，得: %q", snippet(f.modifyCode))
	}
	// ops 走 --args 免注入：newValue 只应出现在 --args，不进 --code。
	if !strings.Contains(f.modifyArgs, "10k") {
		t.Errorf("--args 应含 ops 的 newValue，得: %q", f.modifyArgs)
	}
	if strings.Contains(f.modifyCode, "10k") {
		t.Errorf("--code 不应内联用户 newValue，得: %q", snippet(f.modifyCode))
	}
}

// Source 支持 → 走 Source 快路径：免图页激活（不开 openDocument）。
func TestBatchModifyRoutesToSourceWhenCapable(t *testing.T) {
	f := &routeFake{
		docUpdate: true,
		identity:  `{"projectId":"P9","schematics":[{"name":"Main","board":"B1","pages":["Page1"]}]}`,
		sourceVal: `{"results":[{"designator":"R1","prop":"Value","newValue":"10k","ok":true,"verified":true,"readback":"10k"}],"total":1,"modified":1,"failed":0,"path":"source"}`,
	}
	out, err := newRouteMgr(f).BatchModify(context.Background(), "", "", canvasOps)
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if out.Path != "source" {
		t.Errorf("Path=%q want source", out.Path)
	}
	if f.sourceBatch != 1 {
		t.Errorf("应命中 Source 批量修改一次，sourceBatch=%d", f.sourceBatch)
	}
	if f.opened {
		t.Error("Source 路线不应激活图页（免 openDocument）")
	}
	if !out.Results[0].Verified {
		t.Error("Source 路线应带同源回读 verified")
	}
}

func TestBatchModifyGuards(t *testing.T) {
	f := &routeFake{pages: `[{"uuid":"PG1","name":"Page1"}]`}
	m := newRouteMgr(f)
	// 空 ops：前置拦截、零进程、连能力闸都不触。
	if _, err := m.BatchModify(context.Background(), "", "", nil); err == nil ||
		!strings.Contains(err.Error(), "至少一个操作") {
		t.Fatalf("空 ops err=%v 应含「至少一个操作」", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("空 ops 不应起进程，calls=%d", len(f.calls))
	}
	// 超 100 条：直接拒。
	big := make([]ModifyOp, 101)
	for i := range big {
		big[i] = ModifyOp{Designator: "R", Prop: "Value", NewValue: "x"}
	}
	if _, err := m.BatchModify(context.Background(), "", "", big); err == nil ||
		!strings.Contains(err.Error(), "最多 100") {
		t.Fatalf("超限 err=%v 应含「最多 100」", err)
	}
}

// canvas 路线复用 EnsureOpen 选页纪律：多页且探不到当前页 → 透传 *NeedPageSelectionError，
// 绝不静默改第一张，且不发批量修改 invoke。
func TestBatchModifyCanvasPropagatesPageSelection(t *testing.T) {
	f := &routeFake{
		docUpdate: false,
		pages:     `[{"uuid":"P1","name":"A"},{"uuid":"P2","name":"B"}]`,
	}
	_, err := newRouteMgr(f).BatchModify(context.Background(), "", "", canvasOps)
	var npe *NeedPageSelectionError
	if !errors.As(err, &npe) {
		t.Fatalf("err=%v 应为 *NeedPageSelectionError", err)
	}
	if npe.Reason != "ambiguous" {
		t.Errorf("Reason=%q want ambiguous", npe.Reason)
	}
	if f.modifyCode != "" {
		t.Error("选页反问后不应发 canvas 批量修改 invoke")
	}
}
