package edacli

import (
	"context"
	"strings"
	"testing"
)

// TestNetlistOverview 验证无 net/designator 时返回结构自检态（非原文），且经 --args 传参。
func TestNetlistOverview(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"mode":"overview","compCount":3,"pinTotal":7,"topKeys":["components","nets"]}}`},
	}, &got)}

	r, err := c.Netlist(context.Background(), "sess-1", "", "")
	if err != nil {
		t.Fatalf("Netlist 出错: %v", err)
	}
	if r.Mode != "overview" || r.CompCount != 3 || r.PinTotal != 7 {
		t.Errorf("overview 解析失败: %+v", r)
	}
	if len(r.TopKeys) != 2 {
		t.Errorf("TopKeys=%v", r.TopKeys)
	}
	if len(got) != 1 {
		t.Fatalf("应起一次进程, got=%d", len(got))
	}
	// 值走结构化通道，不拼进 JS 字面量。
	if !hasArg(got[0], "--args") {
		t.Errorf("应带 --args 结构化通道: %v", got[0])
	}
	if a := argAfter(got[0], "--args"); !strings.Contains(a, `"net":""`) || !strings.Contains(a, `"designator":""`) {
		t.Errorf("--args 应含空的 net/designator 对象, 收到 %q", a)
	}
}

// TestNetlistByNet 验证按网络名下钻解析成 pin 清单，且网络名进了 --args。
func TestNetlistByNet(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"mode":"net","net":"VCC","pinCount":2,"pins":[{"designator":"R1","pin":"1","pinName":"A"},{"designator":"U1","pin":"8","pinName":"VCC"}]}}`},
	}, &got)}

	r, err := c.Netlist(context.Background(), "sess-1", "VCC", "")
	if err != nil {
		t.Fatalf("Netlist 出错: %v", err)
	}
	if r.Mode != "net" || r.Net != "VCC" || r.PinCount != 2 || len(r.Pins) != 2 {
		t.Fatalf("net 态解析失败: %+v", r)
	}
	if r.Pins[1].Designator != "U1" || r.Pins[1].PinName != "VCC" {
		t.Errorf("pin 行映射失败: %+v", r.Pins[1])
	}
	if a := argAfter(got[0], "--args"); !strings.Contains(a, "VCC") {
		t.Errorf("网络名应经 --args 传入, 收到 %q", a)
	}
}

// TestNetlistByDesignator 验证按位号下钻解析成器件 props + pin→网络连接。
func TestNetlistByDesignator(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"mode":"component","designator":"U1","props":{"Designator":"U1","Name":"MCU"},"connections":{"1":"VCC","2":"GND"}}}`},
	}, &got)}

	r, err := c.Netlist(context.Background(), "sess-1", "", "U1")
	if err != nil {
		t.Fatalf("Netlist 出错: %v", err)
	}
	if r.Mode != "component" || r.Designator != "U1" {
		t.Fatalf("component 态解析失败: %+v", r)
	}
	if r.Props["Name"] != "MCU" {
		t.Errorf("props 解析失败: %v", r.Props)
	}
	if r.Connections["1"] != "VCC" || r.Connections["2"] != "GND" {
		t.Errorf("connections 解析失败: %v", r.Connections)
	}
}

// TestNetlistComponentNotFound 验证位号查无时透回可读 error 字段。
func TestNetlistComponentNotFound(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: `{"ok":true,"value":{"mode":"component","designator":"ZZ9","error":"找不到位号"}}`},
	}, &got)}

	r, err := c.Netlist(context.Background(), "sess-1", "", "ZZ9")
	if err != nil {
		t.Fatalf("Netlist 不应报错（查无是业务态）: %v", err)
	}
	if r.Error == "" {
		t.Errorf("应带可读 error 字段: %+v", r)
	}
}

// TestNetlistEmptySessionGuard 验证空 sessionID 被 invoke 护栏拦截、不起进程。
func TestNetlistEmptySessionGuard(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{}, &got)}
	if _, err := c.Netlist(context.Background(), "", "VCC", ""); err == nil {
		t.Fatal("空 session 应报错")
	}
	if len(got) != 0 {
		t.Errorf("护栏应先于起进程, got=%d", len(got))
	}
}

// TestNetlistExecutionError 验证网表读取失败时 EXECUTION_ERROR 被可读化上抛。
func TestNetlistExecutionError(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"invoke": {stdout: "EXECUTION_ERROR: eda.sch_Netlist.getNetlist is not a function"},
	}, &got)}
	_, err := c.Netlist(context.Background(), "sess-1", "VCC", "")
	if err == nil {
		t.Fatal("EXECUTION_ERROR 应报错")
	}
	if !strings.Contains(err.Error(), "getNetlist") {
		t.Errorf("错误应保留可读上下文: %v", err)
	}
}
