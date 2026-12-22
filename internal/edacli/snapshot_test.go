package edacli

import (
	"context"
	"strings"
	"testing"
)

// TestSnapshotParses 验证 Snapshot 把 invoke 信封 value 解析成结构化工程快照。
func TestSnapshotParses(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"readyState":"ready","project":{"uuid":"p1","name":"demo"},"schematics":[{"name":"SCH1","board":"B1","pages":[{"uuid":"u1","name":"P1"},{"uuid":"u2","name":"P2"}]}]}}`},
	}, &got)}

	s, err := c.Snapshot(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("Snapshot 出错: %v", err)
	}
	if s.ReadyState != "ready" {
		t.Errorf("ReadyState=%q want ready", s.ReadyState)
	}
	if !strings.Contains(string(s.Project), `"uuid":"p1"`) {
		t.Errorf("Project 原样保留失败: %s", s.Project)
	}
	if len(s.Schematics) != 1 || s.Schematics[0].Name != "SCH1" || s.Schematics[0].Board != "B1" {
		t.Fatalf("Schematics 解析不符: %+v", s.Schematics)
	}
	if s.PageCount() != 2 {
		t.Errorf("PageCount=%d want 2", s.PageCount())
	}
	if s.Schematics[0].Pages[0].UUID != "u1" || s.Schematics[0].Pages[1].Name != "P2" {
		t.Errorf("图页映射不符: %+v", s.Schematics[0].Pages)
	}
}

// TestSnapshotEmptySessionGuard 验证空 sessionID 被 invoke 护栏拦截、不起进程。
func TestSnapshotEmptySessionGuard(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{}, &got)}
	if _, err := c.Snapshot(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "sessionID") {
		t.Errorf("空 sessionID 应报错，实得 %v", err)
	}
	if len(got) != 0 {
		t.Errorf("护栏拦截时不应起进程，实得 %v", got)
	}
}

// TestSnapshotEmptyProject 验证工程尚无原理图时返回空清单而非报错（PageCount=0）。
func TestSnapshotEmptyProject(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"readyState":"ready","project":{},"schematics":[]}}`},
	}, &got)}
	s, err := c.Snapshot(context.Background(), "s")
	if err != nil {
		t.Fatalf("Snapshot 出错: %v", err)
	}
	if len(s.Schematics) != 0 || s.PageCount() != 0 {
		t.Errorf("空工程应 0 图页，实得 %+v", s.Schematics)
	}
}

// TestSnapshotExecutionError 验证底层 EXECUTION_ERROR（如命名空间不符）被可读回传。
func TestSnapshotExecutionError(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: "EXECUTION_ERROR: eda.dmt_Schematic.getAllSchematicsInfo is not a function"},
	}, &got)}
	if _, err := c.Snapshot(context.Background(), "s"); err == nil || !strings.Contains(err.Error(), "EDA API 执行错误") {
		t.Errorf("应回可读执行错误，实得 %v", err)
	}
}
