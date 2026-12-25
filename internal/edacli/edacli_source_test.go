package edacli

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// countDoc 统计假 Runner 记录里对 `doc api` 的调用次数（验缓存命中不重复探）。
func countDoc(got [][]string) int {
	n := 0
	for _, call := range got {
		if len(call) >= 2 && call[1] == "doc" && call[2] == "api" {
			n++
		}
	}
	return n
}

// TestSourceCapableTrue 验证 doc api 探到 update 方法时返回 true，且探测走
// `doc api --class-name SCH_SourcePrimitiveComponent`（不需编辑器在跑）。
func TestSourceCapableTrue(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"doc": {stdout: `{"ok":true,"value":{"methods":[{"name":"get"},{"name":"update"},{"name":"create"}]}}`},
	}, &got)}

	if !c.SourceCapable(context.Background()) {
		t.Fatal("SourceCapable=false want true（doc api 含 update）")
	}
	if countDoc(got) != 1 {
		t.Errorf("doc api 调用 %d 次 want 1", countDoc(got))
	}
	// 断言入参形状：类名走 --class-name 结构化 argv。
	joined := strings.Join(got[0], " ")
	if !strings.Contains(joined, "--class-name") || !strings.Contains(joined, "SCH_SourcePrimitiveComponent") {
		t.Errorf("探测入参=%q 应含 --class-name SCH_SourcePrimitiveComponent", joined)
	}
}

// TestSourceCapableFalseNoUpdate 验证探到类但无 update 方法时返回 false。
func TestSourceCapableFalseNoUpdate(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"doc": {stdout: `{"ok":true,"value":{"methods":[{"name":"get"},{"name":"create"}]}}`},
	}, &got)}

	if c.SourceCapable(context.Background()) {
		t.Error("SourceCapable=true want false（无 update）")
	}
}

// TestSourceCapableFalseOnError 验证 doc api 失败（旧版/裁剪版不支持、进程错误、
// 非 JSON）时保守回 false——能力闸宁可不命中走兜底。
func TestSourceCapableFalseOnError(t *testing.T) {
	cases := map[string]out{
		"进程错误":     {err: errors.New("doc: command not found")},
		"信封失败":     {stdout: `{"ok":false,"error":{"code":"DOC_QUERY_FAILED","message":"no such class"}}`},
		"裸文本错误":    {stdout: "EXECUTION_ERROR: doc api unavailable"},
		"非JSON":    {stdout: "not json at all"},
		"空methods": {stdout: `{"ok":true,"value":{}}`},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			var got [][]string
			c := &Client{exe: "x", run: stub(map[string]out{"doc": o}, &got)}
			if c.SourceCapable(context.Background()) {
				t.Errorf("SourceCapable=true want false（%s）", name)
			}
		})
	}
}

// TestSourceCapableCached 验证结果惰性缓存：多次调用只探一次 doc api，
// 且缓存 false 与缓存 true 一样命中（指针区分「没探过」/「探过但不支持」）。
func TestSourceCapableCached(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"doc": {stdout: `{"ok":true,"value":{"methods":[{"name":"update"}]}}`},
	}, &got)}

	for i := 0; i < 3; i++ {
		if !c.SourceCapable(context.Background()) {
			t.Fatalf("第 %d 次 SourceCapable=false want true", i+1)
		}
	}
	if countDoc(got) != 1 {
		t.Errorf("缓存未命中：doc api 被调 %d 次 want 1", countDoc(got))
	}
}

// TestSourceCapableCachedFalse 验证「探过但不支持」也被缓存：连续调用只探一次，
// 每次都稳定回 false（区别于「没探过」的 nil 语义——缓存后指针非 nil）。
func TestSourceCapableCachedFalse(t *testing.T) {
	var got [][]string
	c := &Client{exe: "x", run: stub(map[string]out{
		"doc": {stdout: `{"ok":true,"value":{"methods":[{"name":"get"}]}}`},
	}, &got)}

	if c.SourceCapable(context.Background()) {
		t.Fatal("首次应 false（无 update）")
	}
	if c.SourceCapable(context.Background()) {
		t.Error("二次仍应 false")
	}
	if countDoc(got) != 1 {
		t.Errorf("false 结果未缓存：doc api 被调 %d 次 want 1", countDoc(got))
	}
	// nil 语义：新建实例缓存应为 nil（未探过），与探过后的非 nil 区分。
	fresh := &Client{exe: "x", run: stub(nil, nil)}
	if fresh.sourceCache != nil {
		t.Error("新建实例 sourceCache 应为 nil（未探过）")
	}
}
