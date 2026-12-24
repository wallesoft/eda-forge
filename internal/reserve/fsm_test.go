package reserve

import (
	"context"
	"errors"
	"testing"

	"github.com/wallesoft/eda-forge/internal/stock"
)

// mustPart 读取某料的 (Stock, Frozen)，测试内联断言用。
func mustPart(t *testing.T, st stock.Store, ccode string) (int, int) {
	t.Helper()
	p, ok, err := st.GetPart(context.Background(), ccode)
	if err != nil || !ok {
		t.Fatalf("取料 %s 失败: ok=%v err=%v", ccode, ok, err)
	}
	return p.Stock, p.Frozen
}

func TestFreezeAndGuards(t *testing.T) {
	m := stock.NewMemStore()
	mach := NewMachine(m)
	ctx := context.Background()
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})

	id, err := mach.Freeze(ctx, stock.Reservation{SchematicRef: "schA", Ccode: "C1", Qty: 3})
	if err != nil {
		t.Fatal(err)
	}
	if s, f := mustPart(t, m, "C1"); s != 10 || f != 3 {
		t.Errorf("冻结应只增 Frozen: stock=%d frozen=%d", s, f)
	}
	if r, ok, _ := m.GetReservation(ctx, id); !ok || r.State != stock.ResReserved {
		t.Errorf("预约应为 reserved: ok=%v %+v", ok, r)
	}

	// 可用不足：拒绝且不改库存
	if _, err := mach.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 8}); !errors.Is(err, stock.ErrInsufficientStock) {
		t.Errorf("超可用应 ErrInsufficientStock, got=%v", err)
	}
	if _, f := mustPart(t, m, "C1"); f != 3 {
		t.Errorf("失败冻结不得改库存, frozen=%d", f)
	}
	// 无 C 码 / 未建档 / 非正数量 均在改动前拒绝
	if _, err := mach.Freeze(ctx, stock.Reservation{Ccode: "  ", Qty: 1}); err == nil {
		t.Error("无码应拒")
	}
	if _, err := mach.Freeze(ctx, stock.Reservation{Ccode: "ZZ", Qty: 1}); !errors.Is(err, stock.ErrNotFound) {
		t.Errorf("未建档应 ErrNotFound, got=%v", err)
	}
	if _, err := mach.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 0}); err == nil {
		t.Error("qty≤0 应拒")
	}
}

func TestCommitReleaseReverseAccounting(t *testing.T) {
	ctx := context.Background()

	// 全圈：freeze→commit→reverse 精确还原
	m := stock.NewMemStore()
	mach := NewMachine(m)
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	id, _ := mach.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 3}) // S10 F3
	if err := mach.Commit(ctx, id); err != nil {                      // S7 F0
		t.Fatal(err)
	}
	if s, f := mustPart(t, m, "C1"); s != 7 || f != 0 {
		t.Errorf("实扣应成对减: stock=%d frozen=%d want 7/0", s, f)
	}
	if err := mach.Reverse(ctx, id); err != nil { // S10 F0（红冲把出库补回）
		t.Fatal(err)
	}
	if s, f := mustPart(t, m, "C1"); s != 10 || f != 0 {
		t.Errorf("红冲应还原总库存: stock=%d frozen=%d want 10/0", s, f)
	}
	if r, _, _ := m.GetReservation(ctx, id); r.State != stock.ResReversed {
		t.Errorf("终态应 reversed: %+v", r.State)
	}

	// freeze→release 归还占用
	m2 := stock.NewMemStore()
	mach2 := NewMachine(m2)
	_ = m2.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	id2, _ := mach2.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 4}) // S10 F4
	if err := mach2.Release(ctx, id2); err != nil {                     // S10 F0
		t.Fatal(err)
	}
	if s, f := mustPart(t, m2, "C1"); s != 10 || f != 0 {
		t.Errorf("释放应归还占用: stock=%d frozen=%d want 10/0", s, f)
	}
}

func TestIllegalAndDoubleTransition(t *testing.T) {
	ctx := context.Background()
	m := stock.NewMemStore()
	mach := NewMachine(m)
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	id, _ := mach.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 3}) // reserved

	// 未实扣不能红冲
	if err := mach.Reverse(ctx, id); !errors.Is(err, ErrBadTransition) {
		t.Errorf("reserved 红冲应 ErrBadTransition, got=%v", err)
	}
	// 双重实扣：第二次拒，且不得二次扣库存
	if err := mach.Commit(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := mach.Commit(ctx, id); !errors.Is(err, ErrBadTransition) {
		t.Errorf("重复 Commit 应 ErrBadTransition, got=%v", err)
	}
	if s, f := mustPart(t, m, "C1"); s != 7 || f != 0 {
		t.Errorf("重复 Commit 不得二次扣: stock=%d frozen=%d", s, f)
	}
	// committed 不能再 Release
	if err := mach.Release(ctx, id); !errors.Is(err, ErrBadTransition) {
		t.Errorf("committed 释放应 ErrBadTransition, got=%v", err)
	}
	// 不存在的预约
	if err := mach.Commit(ctx, 9999); !errors.Is(err, stock.ErrNotFound) {
		t.Errorf("未命中应 ErrNotFound, got=%v", err)
	}
}

func TestFreezeReportAllOrNothing(t *testing.T) {
	ctx := context.Background()
	m := stock.NewMemStore()
	mach := NewMachine(m)
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C2", Stock: 4})

	// 正常：两行 existing 全冻
	rep := &Report{SchematicRef: "schA", Lines: []Line{
		{Ccode: "C1", Qty: 3, OnHand: 3},
		{Ccode: "C2", Qty: 4, OnHand: 4},
	}}
	ids, err := mach.FreezeReport(ctx, rep, 1)
	if err != nil || len(ids) != 2 {
		t.Fatalf("应冻两行: ids=%d err=%v", len(ids), err)
	}
	if _, f := mustPart(t, m, "C1"); f != 3 {
		t.Errorf("C1 应冻 3, got=%d", f)
	}

	// 回滚：第二行超可用（C2 已全冻，可用 0），首行应被回滚归还，整体不落占用
	m2 := stock.NewMemStore()
	mach2 := NewMachine(m2)
	_ = m2.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	_ = m2.UpsertPart(ctx, stock.Part{Ccode: "C2", Stock: 2})
	rep2 := &Report{Lines: []Line{
		{Ccode: "C1", Qty: 5, OnHand: 5},
		{Ccode: "C2", Qty: 9, OnHand: 9}, // 超可用，Freeze 失败
	}}
	if _, err := mach2.FreezeReport(ctx, rep2, 0); !errors.Is(err, stock.ErrInsufficientStock) {
		t.Fatalf("应整体失败, got=%v", err)
	}
	if _, f := mustPart(t, m2, "C1"); f != 0 {
		t.Errorf("回滚后 C1 冻结应归零, got=%d", f)
	}
	// 回滚后不应残留「有效占用」（reserved 态）；被释放的记录作为审计留存可接受
	all, _ := m2.ListReservations(ctx, "")
	for _, r := range all {
		if r.State == stock.ResReserved {
			t.Errorf("回滚后不应残留 reserved 占用: %+v", r)
		}
	}
}

// failStore 注入写失败，验证 Freeze/迁移的失败回补（无孤儿占用）。
type failStore struct {
	stock.Store
	failAdd bool
	failSet bool
}

func (f failStore) AddReservation(ctx context.Context, r stock.Reservation) (int64, error) {
	if f.failAdd {
		return 0, errors.New("boom: add")
	}
	return f.Store.AddReservation(ctx, r)
}

func (f failStore) SetReservationState(ctx context.Context, id int64, s stock.ResState) error {
	if f.failSet {
		return errors.New("boom: set")
	}
	return f.Store.SetReservationState(ctx, id, s)
}

func TestFreezeRollbackOnAddFailure(t *testing.T) {
	ctx := context.Background()
	m := stock.NewMemStore()
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	mach := NewMachine(failStore{Store: m, failAdd: true})

	if _, err := mach.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 3}); err == nil {
		t.Fatal("AddReservation 失败应上抛")
	}
	// 冻结写入应被回退，不留孤儿占用
	if _, f := mustPart(t, m, "C1"); f != 0 {
		t.Errorf("AddReservation 失败须回退 Frozen, got=%d", f)
	}
}

func TestCommitRollbackOnSetFailure(t *testing.T) {
	ctx := context.Background()
	m := stock.NewMemStore()
	_ = m.UpsertPart(ctx, stock.Part{Ccode: "C1", Stock: 10})
	normal := NewMachine(m)
	id, _ := normal.Freeze(ctx, stock.Reservation{Ccode: "C1", Qty: 3}) // S10 F3 reserved

	broken := NewMachine(failStore{Store: m, failSet: true})
	if err := broken.Commit(ctx, id); err == nil {
		t.Fatal("SetReservationState 失败应上抛")
	}
	// 实扣的库存副作用须回补：仍 S10 F3、状态仍 reserved
	if s, f := mustPart(t, m, "C1"); s != 10 || f != 3 {
		t.Errorf("Commit 失败须回补库存, got stock=%d frozen=%d want 10/3", s, f)
	}
	if r, _, _ := m.GetReservation(ctx, id); r.State != stock.ResReserved {
		t.Errorf("状态应仍 reserved, got=%v", r.State)
	}
}
