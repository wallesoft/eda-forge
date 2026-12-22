package edacli

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestSummarizeParses 验证 Summarize 把 invoke 信封 value 解析成整板摘要。
func TestSummarizeParses(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"compCount":2,"comps":[{"d":"R1","name":"10K","fp":"0402","pins":2},{"d":"U1","name":"MCU","fp":"LQFP","pins":3}],"compsTruncated":false,"netCount":1,"netsSample":{"VCC":["R1:1","R1:2","U1:1"]},"netsSampled":1,"topKeys":["components","nets"],"pinnedCompsZero":0}}`},
	}, &got)}

	s, err := c.Summarize(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("Summarize 出错: %v", err)
	}
	if s.CompCount != 2 || len(s.Comps) != 2 {
		t.Fatalf("器件解析失败: compCount=%d comps=%d", s.CompCount, len(s.Comps))
	}
	if s.Comps[0].Designator != "R1" || s.Comps[0].Pins != 2 {
		t.Errorf("器件行映射失败: %+v", s.Comps[0])
	}
	if s.NetCount != 1 || len(s.NetsSample["VCC"]) != 3 {
		t.Errorf("网络样本解析失败: %+v", s.NetsSample)
	}
	if len(got) != 1 {
		t.Fatalf("应起一次进程, got=%d", len(got))
	}
}

// TestSummarizeEmptySessionGuard 验证空 sessionID 被 invoke 护栏拦截、不起进程。
func TestSummarizeEmptySessionGuard(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{}, &got)}
	if _, err := c.Summarize(context.Background(), ""); err == nil {
		t.Fatal("空 session 应报错")
	}
	if len(got) != 0 {
		t.Errorf("护栏应先于起进程, got=%d", len(got))
	}
}

// TestSummarizeExecutionError 验证网表读取失败时 EXECUTION_ERROR 被可读化上抛。
func TestSummarizeExecutionError(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: "EXECUTION_ERROR: eda.sch_Netlist.getNetlist is not a function"},
	}, &got)}
	_, err := c.Summarize(context.Background(), "sess-1")
	if err == nil {
		t.Fatal("EXECUTION_ERROR 应报错")
	}
	if !strings.Contains(err.Error(), "getNetlist") {
		t.Errorf("错误应保留可读上下文: %v", err)
	}
}

// TestEnforceBudgetComps 验证器件超预算时截到上限并置双重截断标记。
func TestEnforceBudgetComps(t *testing.T) {
	s := &Summary{Comps: make([]CompRow, summarizeMaxComps+5)}
	for i := range s.Comps {
		s.Comps[i] = CompRow{Designator: fmt.Sprintf("D%d", i)}
	}
	s.EnforceBudget()
	if len(s.Comps) != summarizeMaxComps {
		t.Fatalf("器件应截到 %d, got=%d", summarizeMaxComps, len(s.Comps))
	}
	if !s.CompsTruncated || !s.Truncated {
		t.Errorf("截断标记应置位: compsTruncated=%v truncated=%v", s.CompsTruncated, s.Truncated)
	}
}

// TestEnforceBudgetNets 验证网络样本超预算时按键升序截断，结果稳定可复现。
func TestEnforceBudgetNets(t *testing.T) {
	s := &Summary{NetsSample: map[string][]string{}}
	for i := 0; i < summarizeMaxNets+3; i++ {
		s.NetsSample[fmt.Sprintf("net%02d", i)] = []string{"X:1"}
	}
	s.EnforceBudget()
	if len(s.NetsSample) != summarizeMaxNets {
		t.Fatalf("网络应截到 %d, got=%d", summarizeMaxNets, len(s.NetsSample))
	}
	if s.NetsSampled != summarizeMaxNets || !s.Truncated {
		t.Errorf("收敛标记/计数错误: sampled=%d truncated=%v", s.NetsSampled, s.Truncated)
	}
	// 保留的应是升序最小的 summarizeMaxNets 个（net00..net(N-1)），最大的三个被弃。
	if _, ok := s.NetsSample["net00"]; !ok {
		t.Error("应保留最小键 net00")
	}
	if _, ok := s.NetsSample[fmt.Sprintf("net%02d", summarizeMaxNets+2)]; ok {
		t.Error("应弃最大键")
	}
}

// TestNetListSorted 验证 NetList 按键升序返回样本网络名。
func TestNetListSorted(t *testing.T) {
	s := &Summary{NetsSample: map[string][]string{"VCC": nil, "GND": nil, "SIG": nil}}
	list := s.NetList()
	want := []string{"GND", "SIG", "VCC"}
	if strings.Join(list, ",") != strings.Join(want, ",") {
		t.Errorf("NetList=%v want %v", list, want)
	}
}
