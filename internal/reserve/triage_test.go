package reserve

import (
	"context"
	"errors"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
	"github.com/wallesoft/eda-forge/internal/stock"
)

func newStore(parts ...stock.Part) stock.Store {
	m := stock.NewMemStore()
	for _, p := range parts {
		_ = m.UpsertPart(context.Background(), p)
	}
	return m
}

func TestTriageAllExisting(t *testing.T) {
	st := newStore(stock.Part{Ccode: "C1", Stock: 10})
	rep, err := Triage(context.Background(), st, "schA", []Demand{{Ccode: "C1", Name: "R", Qty: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.FullyCovered() {
		t.Error("库存充足应齐套")
	}
	if rep.TotalOnHand != 4 || rep.TotalPurchase != 0 || rep.TotalDemand != 4 {
		t.Errorf("总量错: onhand=%d purchase=%d demand=%d", rep.TotalOnHand, rep.TotalPurchase, rep.TotalDemand)
	}
	ex := rep.Existing()
	if len(ex) != 1 || ex[0].OnHand != 4 || ex[0].Shortfall != 0 {
		t.Errorf("existing 桶错: %+v", ex)
	}
	if len(rep.Purchase()) != 0 {
		t.Error("无缺口时 purchase 应空")
	}
}

func TestTriagePurchaseWhenNoStock(t *testing.T) {
	st := newStore() // 空库存
	// C1 未建档；C 码为空的无码料 → 均整行入 purchase
	rep, err := Triage(context.Background(), st, "", []Demand{{Ccode: "C1", Qty: 5}, {Ccode: "", Name: "MCU", Qty: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalOnHand != 0 {
		t.Errorf("无库存不应有任何可占, onhand=%d", rep.TotalOnHand)
	}
	if rep.TotalPurchase != 7 {
		t.Errorf("全部应转采购, purchase=%d", rep.TotalPurchase)
	}
	if len(rep.Existing()) != 0 || len(rep.Purchase()) != 2 {
		t.Errorf("桶分类错: existing=%d purchase=%d", len(rep.Existing()), len(rep.Purchase()))
	}
}

func TestTriagePartialSplitNoOversell(t *testing.T) {
	// C1 总 5 冻 2 → 可用 3；需求 10 → 可占 3、需购 7
	st := newStore(stock.Part{Ccode: "C1", Stock: 5, Frozen: 2})
	rep, err := Triage(context.Background(), st, "", []Demand{{Ccode: "C1", Qty: 10}})
	if err != nil {
		t.Fatal(err)
	}
	l := rep.Lines[0]
	if l.OnHand != 3 || l.Shortfall != 7 || l.Qty != 10 {
		t.Errorf("部分拆分错: %+v", l)
	}
	// 无负库存 / 不超占不变量
	for _, ln := range rep.Lines {
		if ln.OnHand < 0 || ln.Shortfall < 0 {
			t.Errorf("出现负数: %+v", ln)
		}
		if ln.OnHand+ln.Shortfall != ln.Qty {
			t.Errorf("可占+需购应=总需求: %+v", ln)
		}
		if ln.OnHand > 3 {
			t.Errorf("可占不得超过可用 3: %+v", ln)
		}
	}
	if rep.FullyCovered() {
		t.Error("有缺口不应判齐套")
	}
}

func TestTriageDedupAggregationCaseInsensitive(t *testing.T) {
	st := newStore(stock.Part{Ccode: "C1", Stock: 100})
	// 同 C 码不同大小写 → 合并；qty 相加
	rep, err := Triage(context.Background(), st, "", []Demand{{Ccode: "c1", Name: "R", Qty: 3}, {Ccode: "C1", Qty: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Lines) != 1 || rep.Lines[0].Qty != 7 {
		t.Fatalf("同码应聚合为一行 qty=7: %+v", rep.Lines)
	}
	if rep.Lines[0].Name != "R" {
		t.Errorf("名称取首个非空, got=%q", rep.Lines[0].Name)
	}
}

func TestTriageNameFallbackForUncoded(t *testing.T) {
	st := newStore()
	// 两条无码同名的合并、异名各成一行
	rep, err := Triage(context.Background(), st, "", []Demand{
		{Ccode: "", Name: "74HC", Qty: 2},
		{Ccode: "", Name: "74HC", Qty: 3},
		{Ccode: "", Name: "LED", Qty: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Lines) != 2 {
		t.Fatalf("无码应按名称聚合为 2 行: %+v", rep.Lines)
	}
	if rep.Lines[0].Qty != 5 || rep.Lines[1].Qty != 1 {
		t.Errorf("名称聚合数量错: %+v", rep.Lines)
	}
}

func TestTriageSkipsNonPositive(t *testing.T) {
	st := newStore(stock.Part{Ccode: "C1", Stock: 10})
	_, err := Triage(context.Background(), st, "", []Demand{{Ccode: "C1", Qty: 0}, {Ccode: "C1", Qty: -5}})
	if !errors.Is(err, ErrEmptyDemand) {
		t.Errorf("全非正数量应报空, got=%v", err)
	}
}

func TestTriageEmpty(t *testing.T) {
	st := newStore()
	if _, err := Triage(context.Background(), st, "", nil); !errors.Is(err, ErrEmptyDemand) {
		t.Errorf("空需求应报 ErrEmptyDemand, got=%v", err)
	}
}

func TestTriageLineOrderStable(t *testing.T) {
	st := newStore(stock.Part{Ccode: "C2", Stock: 10})
	rep, err := Triage(context.Background(), st, "", []Demand{{Ccode: "C2", Qty: 1}, {Ccode: "C1", Qty: 1}})
	if err != nil {
		t.Fatal(err)
	}
	// 按首次出现顺序：C2 先于 C1
	if rep.Lines[0].Ccode != "C2" || rep.Lines[1].Ccode != "C1" {
		t.Errorf("行序应按首现顺序: %+v", rep.Lines)
	}
}

// errLookup 让 available 直接返回错误，验证错误沿分诊链上抛。
type errLookup struct{ err error }

func (e errLookup) available(context.Context, string) (int, bool, error) {
	return 0, false, e.err
}

func TestTriagePropagatesLookupError(t *testing.T) {
	sentinel := errors.New("db down")
	_, err := triage(context.Background(), errLookup{sentinel}, "", []Demand{{Ccode: "C1", Qty: 2}})
	if !errors.Is(err, sentinel) {
		t.Errorf("应上抛底层错, got=%v", err)
	}
}

func TestDemandsFromBom(t *testing.T) {
	if DemandsFromBom(nil) != nil {
		t.Error("nil Bom 应回 nil")
	}
	b := &edacli.Bom{Items: []edacli.BomItem{
		{Ccode: "C1", Value: "10K", Qty: 2},
		{Ccode: "", Value: "MCU", Qty: 1},
	}}
	ds := DemandsFromBom(b)
	if len(ds) != 2 || ds[0].Ccode != "C1" || ds[0].Name != "10K" || ds[0].Qty != 2 || ds[1].Name != "MCU" {
		t.Errorf("Bom→Demand 映射错: %+v", ds)
	}
}
