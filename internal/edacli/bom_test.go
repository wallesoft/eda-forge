package edacli

import (
	"context"
	"strings"
	"testing"
)

// TestBomParses 验证 Bom 把 invoke 信封 value 解析成聚合物料清单。
func TestBomParses(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"items":[{"ccode":"C123","designators":["R1","R2"],"value":"10K","fp":"0402","qty":2},{"ccode":"","designators":["U1"],"value":"MCU","fp":"LQFP","qty":1}],"itemCount":2,"codedCount":1,"truncated":false}}`},
	}, &got)}

	b, err := c.Bom(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("Bom 出错: %v", err)
	}
	if b.ItemCount != 2 || len(b.Items) != 2 {
		t.Fatalf("行数解析失败: itemCount=%d items=%d", b.ItemCount, len(b.Items))
	}
	if b.CodedCount != 1 {
		t.Errorf("有码行数应为 1, got=%d", b.CodedCount)
	}
	if b.Items[0].Ccode != "C123" || b.Items[0].Qty != 2 || len(b.Items[0].Designators) != 2 {
		t.Errorf("首行映射失败: %+v", b.Items[0])
	}
	if b.Items[1].Ccode != "" || b.Items[1].Designators[0] != "U1" {
		t.Errorf("无码行映射失败: %+v", b.Items[1])
	}
	if b.Truncated {
		t.Error("未超限不应置 Truncated")
	}
	if len(got) != 1 {
		t.Fatalf("应起一次进程, got=%d", len(got))
	}
	// 探针：JS 走 getNetlist 聚合，代码里应含该 API。
	if !strings.Contains(strings.Join(got[0], " "), "getNetlist") {
		t.Error("--code 应含 getNetlist 聚合调用")
	}
}

// TestBomEmptySessionGuard 验证空 sessionID 被 invoke 护栏拦截、不起进程。
func TestBomEmptySessionGuard(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{}, &got)}
	if _, err := c.Bom(context.Background(), ""); err == nil {
		t.Fatal("空 session 应报错")
	}
	if len(got) != 0 {
		t.Errorf("护栏应先于起进程, got=%d", len(got))
	}
}

// TestBomExecutionError 验证网表读取失败时 EXECUTION_ERROR 被可读化上抛。
func TestBomExecutionError(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: "EXECUTION_ERROR: eda.sch_Netlist.getNetlist is not a function"},
	}, &got)}
	_, err := c.Bom(context.Background(), "sess-1")
	if err == nil {
		t.Fatal("EXECUTION_ERROR 应报错")
	}
	if !strings.Contains(err.Error(), "getNetlist") {
		t.Errorf("错误应保留可读上下文: %v", err)
	}
}

// TestBomEnforceBudget 验证行数超预算时截到上限并置 Truncated，但 ItemCount/CodedCount 仍反映全量。
func TestBomEnforceBudget(t *testing.T) {
	b := &Bom{
		Items:      make([]BomItem, bomMaxItems+5),
		ItemCount:  bomMaxItems + 5,
		CodedCount: bomMaxItems + 5,
	}
	for i := range b.Items {
		b.Items[i] = BomItem{Ccode: "C1", Designators: []string{"R1"}, Qty: 1}
	}
	b.EnforceBudget()
	if len(b.Items) != bomMaxItems {
		t.Fatalf("行应截到 %d, got=%d", bomMaxItems, len(b.Items))
	}
	if !b.Truncated {
		t.Error("超限应置 Truncated")
	}
	if b.ItemCount != bomMaxItems+5 || b.CodedCount != bomMaxItems+5 {
		t.Errorf("全量计数不应被样本截断影响: itemCount=%d coded=%d", b.ItemCount, b.CodedCount)
	}
}

// TestBomSortDesignators 验证每行位号升序，稳定可 diff。
func TestBomSortDesignators(t *testing.T) {
	b := &Bom{Items: []BomItem{{Designators: []string{"R10", "R2", "R1"}}}}
	b.SortDesignators()
	want := []string{"R1", "R10", "R2"} // 字符串升序（非自然序，但与 JS 侧 .sort() 一致）
	if strings.Join(b.Items[0].Designators, ",") != strings.Join(want, ",") {
		t.Errorf("位号序=%v want %v", b.Items[0].Designators, want)
	}
}
