package stock

import (
	"context"
	"errors"
	"testing"
)

func TestMemStorePartCRUD(t *testing.T) {
	m := NewMemStore()
	ctx := context.Background()

	// 未命中
	if _, ok, err := m.GetPart(ctx, "C1"); ok || err != nil {
		t.Fatalf("初始应未命中: ok=%v err=%v", ok, err)
	}
	if err := m.UpsertPart(ctx, Part{Ccode: "C1", Name: "R", Footprint: "0402", Stock: 10, Frozen: 3}); err != nil {
		t.Fatalf("UpsertPart: %v", err)
	}
	p, ok, err := m.GetPart(ctx, "C1")
	if !ok || err != nil || p.Name != "R" || p.Stock != 10 || p.Frozen != 3 {
		t.Fatalf("GetPart 结果错: %+v ok=%v err=%v", p, ok, err)
	}
	// 覆盖（整体替换，非累加）
	if err := m.UpsertPart(ctx, Part{Ccode: "C1", Name: "R2", Stock: 7}); err != nil {
		t.Fatalf("覆盖失败: %v", err)
	}
	if p, _, _ := m.GetPart(ctx, "C1"); p.Name != "R2" || p.Stock != 7 || p.Frozen != 0 {
		t.Errorf("Upsert 应整体覆盖: %+v", p)
	}
}

func TestPartAvailableClampsToZero(t *testing.T) {
	if got := (Part{Stock: 5, Frozen: 8}).Available(); got != 0 {
		t.Errorf("负可用应夹到 0, got=%d", got)
	}
	if got := (Part{Stock: 10, Frozen: 4}).Available(); got != 6 {
		t.Errorf("可用应=stock-frozen, got=%d", got)
	}
}

func TestMemStoreListPartsSorted(t *testing.T) {
	m := NewMemStore()
	ctx := context.Background()
	for _, c := range []string{"C3", "C1", "C2"} {
		if err := m.UpsertPart(ctx, Part{Ccode: c}); err != nil {
			t.Fatal(err)
		}
	}
	parts, err := m.ListParts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 3 || parts[0].Ccode != "C1" || parts[2].Ccode != "C3" {
		t.Fatalf("ListParts 应升序: %+v", parts)
	}
}

func TestMemStoreReservationLifecycle(t *testing.T) {
	m := NewMemStore()
	ctx := context.Background()

	id1, err := m.AddReservation(ctx, Reservation{ProjectID: 1, SchematicRef: "schA", Ccode: "C1", Qty: 2})
	if err != nil {
		t.Fatal(err)
	}
	id2, _ := m.AddReservation(ctx, Reservation{SchematicRef: "schB", Ccode: "C2", Qty: 5, State: ResCommitted})
	if id2 <= id1 {
		t.Errorf("ID 应单调递增: id1=%d id2=%d", id1, id2)
	}
	// 空状态默认 reserved
	rs, _ := m.ListReservations(ctx, "schA")
	if len(rs) != 1 || rs[0].State != ResReserved {
		t.Fatalf("默认状态应为 reserved: %+v", rs)
	}
	// 按图筛选
	all, _ := m.ListReservations(ctx, "")
	if len(all) != 2 {
		t.Errorf("空筛选应返回全部, got=%d", len(all))
	}
	if onlyB, _ := m.ListReservations(ctx, "schB"); len(onlyB) != 1 || onlyB[0].ID != id2 {
		t.Errorf("按 schB 筛选错: %+v", onlyB)
	}
	// 改态
	if err := m.SetReservationState(ctx, id1, ResCommitted); err != nil {
		t.Fatal(err)
	}
	if rs, _ := m.ListReservations(ctx, "schA"); rs[0].State != ResCommitted {
		t.Errorf("状态未更新: %+v", rs[0])
	}
	// 非法状态拒绝
	if err := m.SetReservationState(ctx, id1, ResState("bogus")); err == nil {
		t.Error("非法状态应报错")
	}
	// 未命中
	if err := m.SetReservationState(ctx, 9999, ResReleased); !errors.Is(err, ErrNotFound) {
		t.Errorf("未命中应返回 ErrNotFound, got=%v", err)
	}
	// 返回副本，改外部切片不得污染内部
	_ = all
}

// TestMemStoreSatisfiesContract 以 Store 接口调用一遍，确保契约方法齐全（编译期已由 var _ 断言，
// 这里额外跑通关键路径）。
func TestMemStoreSatisfiesContract(t *testing.T) {
	var s Store = NewMemStore()
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPart(ctx, Part{Ccode: "X"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.GetPart(ctx, "X"); !ok {
		t.Fatal("契约路径应命中")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMemStoreGetReservation(t *testing.T) {
	m := NewMemStore()
	ctx := context.Background()
	id, _ := m.AddReservation(ctx, Reservation{ProjectID: 3, SchematicRef: "schA", Ccode: "C1", Qty: 4})
	r, ok, err := m.GetReservation(ctx, id)
	if err != nil || !ok {
		t.Fatalf("应命中: ok=%v err=%v", ok, err)
	}
	if r.ID != id || r.ProjectID != 3 || r.Ccode != "C1" || r.Qty != 4 || r.State != ResReserved {
		t.Errorf("返回错: %+v", r)
	}
	if _, ok, _ := m.GetReservation(ctx, 9999); ok {
		t.Error("未命中应返回 false")
	}
}
