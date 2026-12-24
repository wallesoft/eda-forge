package reserve

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
	"github.com/wallesoft/eda-forge/internal/stock"
)

// 假桩端到端：把「画完图 → 一键落库存预约」整条链跑通——
// edacli.Client(假 Runner 回放 getNetlist 聚合后的 BOM 信封) → Bom() → Machine.Reserve
// (Triage + FreezeReport) → Commit/Release/Reverse 全圈，断言库存与预约一致。
//
// 诚实边界：jsBomExtract 的 EDA 内 JS 聚合逻辑在 edacli 单测里已用 stub 覆盖；本测把 CLI 进程
// 这一层假桩为「已聚合好的 BOM 信封」，验证的是 Go 侧从提取调用到库存落库的编排接线，而非重跑 JS。

const e2eBomJSON = `{"items":[` +
	`{"ccode":"C1","designators":["R1","R2"],"value":"10K","fp":"0402","qty":2},` +
	`{"ccode":"C2","designators":["C3","C4","C5"],"value":"100nF","fp":"0402","qty":3},` +
	`{"ccode":"","designators":["D1"],"value":"LED","fp":"","qty":1}],` +
	`"itemCount":3,"codedCount":2,"truncated":false}`

// fakeEDA 返回一个走 invoke --code ...getNetlist... 路径、回放固定 BOM 信封的假 Runner，并回调用次数指针。
func fakeEDA(bomJSON string, calls *int) edacli.Runner {
	return func(_ context.Context, _ string, args ...string) (string, string, error) {
		*calls++
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "invoke") || !strings.Contains(joined, "getNetlist") {
			return "", "", fmt.Errorf("假桩：期望 invoke --code 含 getNetlist 的 BOM 提取，got: %.120s", joined)
		}
		return `{"ok":true,"value":` + bomJSON + `}`, "", nil
	}
}

func TestReserveEndToEnd(t *testing.T) {
	ctx := context.Background()

	// 库存：C1 有 5（够占 2），C2 有 2（需求 3 只够占 2、缺 1 转采购），LED 无码整行采购。
	m := stock.NewMemStore()
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Name: "10K", Stock: 5})
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C2", Name: "100nF", Stock: 2})

	calls := 0
	client := edacli.NewClient(`X:\fake\lceda-pro.exe`, fakeEDA(e2eBomJSON, &calls))
	bom, err := client.Bom(ctx, "sess-1")
	if err != nil {
		t.Fatal("Bom 提取失败:", err)
	}
	if calls == 0 {
		t.Fatal("假桩 CLI 应被调用")
	}
	if bom.ItemCount != 3 || bom.CodedCount != 2 {
		t.Fatalf("Bom 解析错: %+v", bom)
	}

	// 一键预约。
	mach := NewMachine(m)
	res, err := mach.Reserve(ctx, bom, "schMain", 42)
	if err != nil {
		t.Fatal("Reserve 失败:", err)
	}
	rep := res.Report

	// 分诊账目：总需求 6、可占 4（C1:2 + C2:2）、需购 2（C2 缺 1 + LED 1）。
	if rep.TotalDemand != 6 || rep.TotalOnHand != 4 || rep.TotalPurchase != 2 {
		t.Errorf("分诊合计错: demand=%d onhand=%d purchase=%d", rep.TotalDemand, rep.TotalOnHand, rep.TotalPurchase)
	}
	if rep.FullyCovered() {
		t.Error("有缺口不应齐套")
	}
	if len(res.FrozenIDs) != 2 {
		t.Fatalf("应冻结两行 existing, got=%d", len(res.FrozenIDs))
	}
	// 冻结后库存：C1 冻 2、C2 冻 2，总量不动。
	if s, f := partOf(t, m, "C1"); s != 5 || f != 2 {
		t.Errorf("C1 冻结后 stock/frozen=%d/%d want 5/2", s, f)
	}
	if s, f := partOf(t, m, "C2"); s != 2 || f != 2 {
		t.Errorf("C2 冻结后 stock/frozen=%d/%d want 2/2", s, f)
	}
	// 预约按原理图归组，全为 reserved。
	rsv, _ := m.ListReservations(ctx, "schMain")
	if len(rsv) != 2 {
		t.Fatalf("schMain 应有 2 条预约, got=%d", len(rsv))
	}
	for _, r := range rsv {
		if r.State != stock.ResReserved || r.ProjectID != 42 {
			t.Errorf("预约应 reserved 且归项目 42: %+v", r)
		}
	}

	c1ID, c2ID := res.FrozenIDs[0], res.FrozenIDs[1]

	// 投产实扣 C1：stock 5→3、frozen 2→0（可用不变），态 committed。
	if err := mach.Commit(ctx, c1ID); err != nil {
		t.Fatal(err)
	}
	if s, f := partOf(t, m, "C1"); s != 3 || f != 0 {
		t.Errorf("C1 实扣后=%d/%d want 3/0", s, f)
	}
	// 红冲 C1：出库补回，stock 3→5、frozen 仍 0，回到冻结前。
	if err := mach.Reverse(ctx, c1ID); err != nil {
		t.Fatal(err)
	}
	if s, f := partOf(t, m, "C1"); s != 5 || f != 0 {
		t.Errorf("C1 红冲后=%d/%d want 5/0（还原）", s, f)
	}

	// 释放 C2 预约（未实扣撤销）：frozen 2→0、stock 不变。
	if err := mach.Release(ctx, c2ID); err != nil {
		t.Fatal(err)
	}
	if s, f := partOf(t, m, "C2"); s != 2 || f != 0 {
		t.Errorf("C2 释放后=%d/%d want 2/0", s, f)
	}

	// 终局：两料均回到初始总量、无冻结；无残留 reserved 占用（无孤儿）。
	if all, _ := m.ListReservations(ctx, ""); len(all) != 2 {
		t.Errorf("预约记录应留存两条（审计）, got=%d", len(all))
	}
	for _, r := range all2(t, m) {
		if r.State == stock.ResReserved {
			t.Errorf("不应残留 reserved 孤儿占用: %+v", r)
		}
	}
}

func TestReserveEmptyBom(t *testing.T) {
	ctx := context.Background()
	m := stock.NewMemStore()
	calls := 0
	client := edacli.NewClient(`X:\fake\lceda-pro.exe`, fakeEDA(`{"items":[],"itemCount":0,"codedCount":0}`, &calls))
	bom, err := client.Bom(ctx, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	mach := NewMachine(m)
	if _, err := mach.Reserve(ctx, bom, "sch", 0); !errors.Is(err, ErrEmptyDemand) {
		t.Errorf("空 BOM 应 ErrEmptyDemand, got=%v", err)
	}
	// 空 BOM 不得建任何预约 / 动库存。
	if all, _ := m.ListReservations(ctx, ""); len(all) != 0 {
		t.Errorf("空 BOM 不应落预约, got=%d", len(all))
	}
}

// partOf 读取某料的 (Stock, Frozen)。
func partOf(t *testing.T, st stock.Store, ccode string) (int, int) {
	t.Helper()
	p, ok, err := st.GetPart(context.Background(), ccode)
	if err != nil || !ok {
		t.Fatalf("取料 %s 失败 ok=%v err=%v", ccode, ok, err)
	}
	return p.Stock, p.Frozen
}

// all2 列全部预约（辅助终局断言）。
func all2(t *testing.T, st stock.Store) []stock.Reservation {
	t.Helper()
	r, _ := st.ListReservations(context.Background(), "")
	return r
}
