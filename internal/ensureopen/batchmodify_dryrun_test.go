package ensureopen

import (
	"context"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// previewFake 只读预览桩：捕获 batch invoke 的 --code/--args，用于断言 dry-run 脚本 get-only
// （不含 .update( / .modify(）。分派仍把最具体的 API 放前：Source 认 sch_SourcePrimitiveComponent、
// canvas 认 getNetlist（canvas 预览码不含 modify）。
type previewFake struct {
	docUpdate   bool
	pages       string
	identity    string
	sourceVal   string
	canvasVal   string
	calls       [][]string
	previewCode string
	previewArgs string
	opened      bool
	sourceBatch int
}

func (f *previewFake) run(_ context.Context, _ string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{}, args...))
	if len(args) == 0 {
		return "", "", errNoArgs
	}
	switch args[0] {
	case "session":
		return `{"ok":true,"value":[{"sessionId":"U1","status":"alive","origin":"user","path":null}]}`, "", nil
	case "doc": // SourceCapable 探测
		if f.docUpdate {
			return `{"ok":true,"value":{"methods":[{"name":"get"},{"name":"update"}]}}`, "", nil
		}
		return `{"ok":true,"value":{"methods":[{"name":"get"}]}}`, "", nil
	case "invoke":
		code := argAfter(args, "--code")
		switch {
		case strings.Contains(code, "sch_SourcePrimitiveComponent"):
			f.sourceBatch++
			f.previewCode = code
			f.previewArgs = argAfter(args, "--args")
			return `{"ok":true,"value":` + f.sourceVal + `}`, "", nil
		case strings.Contains(code, "getNetlist"):
			f.previewCode = code
			f.previewArgs = argAfter(args, "--args")
			return `{"ok":true,"value":` + f.canvasVal + `}`, "", nil
		case strings.Contains(code, "getCurrentProjectInfo"):
			return `{"ok":true,"value":` + f.identity + `}`, "", nil
		case strings.Contains(code, "getReadyState"):
			return `{"ok":true,"value":"ready"}`, "", nil
		case strings.Contains(code, "getAllSchematicPagesInfo"):
			return `{"ok":true,"value":` + f.pages + `}`, "", nil
		case strings.Contains(code, "getAllSchematicsInfo"):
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

func newPreviewMgr(f *previewFake) *Manager {
	return New(edacli.NewClient("x", f.run))
}

// Source dry-run：只读 get、脚本绝不 update、免激活；Path=source；现值/是否会变解析正确。
func TestBatchModifyDryRunSourceReadOnly(t *testing.T) {
	f := &previewFake{
		docUpdate: true,
		identity:  `{"projectId":"P9","schematics":[{"name":"Main","board":"B1","pages":["Page1"]}]}`,
		sourceVal: `{"results":[{"designator":"R1","prop":"Value","newValue":"10k","current":"1k","willChange":true,"ok":true,"readback":"1k"}],"total":1,"modified":1,"failed":0,"path":"source"}`,
	}
	out, err := newPreviewMgr(f).BatchModifyDryRun(context.Background(), "", "", canvasOps)
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if out.Path != "source" {
		t.Errorf("Path=%q want source", out.Path)
	}
	if out.Modified != 1 || out.Failed != 0 {
		t.Errorf("counts=%d/%d want 1/0", out.Modified, out.Failed)
	}
	r := out.Results[0]
	if !r.WillChange || !r.OK {
		t.Errorf("willChange=%v ok=%v want true/true", r.WillChange, r.OK)
	}
	if s, _ := r.Current.(string); s != "1k" {
		t.Errorf("current=%v want 1k", r.Current)
	}
	// get-only：脚本含 get 但绝不含 update。
	if !strings.Contains(f.previewCode, "sch_SourcePrimitiveComponent") || strings.Contains(f.previewCode, ".update(") {
		t.Errorf("source dry-run 脚本应 get-only 无 update，得: %q", snippet(f.previewCode))
	}
	if f.opened {
		t.Error("Source dry-run 不应激活图页（免 openDocument）")
	}
	// newValue 只进 --args 不进 --code。
	if !strings.Contains(f.previewArgs, "10k") || strings.Contains(f.previewCode, "10k") {
		t.Errorf("ops 应走 --args 不进 --code，args=%q codeHas10k=%v", f.previewArgs, strings.Contains(f.previewCode, "10k"))
	}
}

// canvas dry-run：getNetlist 读现值、脚本绝不 modify；Path=canvas；现值==新值 → modified 0。
func TestBatchModifyDryRunCanvasReadOnly(t *testing.T) {
	f := &previewFake{
		docUpdate: false,
		pages:     `[{"uuid":"PG1","name":"Page1"}]`,
		canvasVal: `{"results":[{"designator":"R1","prop":"Value","newValue":"10k","current":"10k","willChange":false,"ok":true,"readback":"10k"}],"total":1,"modified":0,"failed":0}`,
	}
	out, err := newPreviewMgr(f).BatchModifyDryRun(context.Background(), "", "", canvasOps)
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if out.Path != "canvas" {
		t.Errorf("Path=%q want canvas", out.Path)
	}
	if out.Modified != 0 {
		t.Errorf("现值==新值，modified 应 0，得 %d", out.Modified)
	}
	if !strings.Contains(f.previewCode, "getNetlist") || strings.Contains(f.previewCode, ".modify(") {
		t.Errorf("canvas dry-run 脚本应只读无 modify，得: %q", snippet(f.previewCode))
	}
	if !f.opened {
		t.Error("canvas dry-run 应经 EnsureOpen 激活以取 netlist")
	}
	if f.sourceBatch != 0 {
		t.Errorf("不该命中 Source，sourceBatch=%d", f.sourceBatch)
	}
}

// 护栏：空 ops 与超 100 条前置拦截、零进程（连能力闸都不触）。
func TestBatchModifyDryRunGuards(t *testing.T) {
	f := &previewFake{pages: `[{"uuid":"PG1","name":"Page1"}]`}
	m := newPreviewMgr(f)
	if _, err := m.BatchModifyDryRun(context.Background(), "", "", nil); err == nil ||
		!strings.Contains(err.Error(), "至少一个操作") {
		t.Fatalf("空 ops err=%v 应含「至少一个操作」", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("空 ops 不应起进程，calls=%d", len(f.calls))
	}
	big := make([]ModifyOp, 101)
	for i := range big {
		big[i] = ModifyOp{Designator: "R", Prop: "Value", NewValue: "x"}
	}
	if _, err := m.BatchModifyDryRun(context.Background(), "", "", big); err == nil ||
		!strings.Contains(err.Error(), "最多 100") {
		t.Fatalf("超限 err=%v 应含「最多 100」", err)
	}
}
