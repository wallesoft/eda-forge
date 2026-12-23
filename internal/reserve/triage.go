// Package reserve 是 BOM→库存联动的编排层：把读侧抽出的 BOM 与库存参照（internal/stock）
// 结合，先做「existing / purchase」分诊（本文件），再由状态机片负责冻结→实扣→红冲的落库推进。
//
// 分诊是只读的规划：它只查库存可用量、算出每行「可占多少、需购多少」，绝不写库存——占用与
// 出库的原子推进属片4。这样分诊可独立测、可反复预览（齐套/缺料看板即消费此报告），且天然满足
// 「无负库存」：可占量恒为 min(可用, 需求)，不会超占。
package reserve

import (
	"context"
	"errors"
	"strings"

	"github.com/wallesoft/eda-forge/internal/edacli"
	"github.com/wallesoft/eda-forge/internal/stock"
)

// ErrEmptyDemand 表示 BOM 明细无有效需求行（全空或数量均 ≤ 0），无法分诊。
var ErrEmptyDemand = errors.New("BOM 明细为空，无可分诊需求")

// Demand 是一条（未去重的）物料需求：来自 BOM 行的 C 码 / 名称 / 数量。
type Demand struct {
	Ccode string
	Name  string
	Qty   int
}

// DemandsFromBom 把 edacli.Bom 转成分诊输入：每行取 Ccode、以 Value 作名称、Qty 作需求数量。
// BOM 已在 EDA 侧按 C 码聚合过，这里只是换型，Triage 内仍会再做一次防御性去重聚合。
func DemandsFromBom(b *edacli.Bom) []Demand {
	if b == nil {
		return nil
	}
	out := make([]Demand, 0, len(b.Items))
	for _, it := range b.Items {
		out = append(out, Demand{Ccode: it.Ccode, Name: it.Value, Qty: it.Qty})
	}
	return out
}

// Line 是分诊后的一行归并需求，按库存可用量拆成「可占 / 需购」两段。
// OnHand 是可立即占用的数量（=min(可用, 需求)，仅当 C 码命中建档料时 > 0）；
// Shortfall 是需采购的缺口（=Qty−OnHand）。恒有 0 ≤ OnHand ≤ Qty、OnHand+Shortfall=Qty。
type Line struct {
	Ccode     string
	Name      string
	Qty       int // 总需求
	OnHand    int // existing：可用库存可占部分
	Shortfall int // purchase：需采购部分
}

// Report 是一次分诊的完整产出，供上层展示（齐套/缺料）与后续状态机执行。
type Report struct {
	SchematicRef string
	Lines        []Line // 按首次出现顺序，稳定可复现

	TotalDemand   int
	TotalOnHand   int // 可占合计（existing 侧）
	TotalPurchase int // 需购合计（purchase 侧）
}

// Existing 返回有可占部分的行（OnHand>0），即 existing 桶。
func (r *Report) Existing() []Line {
	return r.filter(func(l Line) bool { return l.OnHand > 0 })
}

// Purchase 返回有采购缺口的行（Shortfall>0），即 purchase 桶（含完全无货/无码的整行）。
func (r *Report) Purchase() []Line {
	return r.filter(func(l Line) bool { return l.Shortfall > 0 })
}

// FullyCovered 报告是否全部需求均可由现有库存覆盖（无采购缺口）——齐套判定。
func (r *Report) FullyCovered() bool { return r.TotalPurchase == 0 }

func (r *Report) filter(pred func(Line) bool) []Line {
	out := make([]Line, 0, len(r.Lines))
	for _, l := range r.Lines {
		if pred(l) {
			out = append(out, l)
		}
	}
	return out
}

// lookup 是分诊对库存的只读依赖面：给定 C 码返回可用量与是否命中建档料。抽成接口，
// 使 Triage 既可对接 stock.Store，又能在测试里以闭包注入，且不牵连任何写路径。
type lookup interface {
	available(ctx context.Context, ccode string) (avail int, found bool, err error)
}

// storeLookup 把 stock.Store 适配成 lookup：C 码命中档案则取 Available()。
type storeLookup struct{ st stock.Store }

func (s storeLookup) available(ctx context.Context, ccode string) (int, bool, error) {
	if strings.TrimSpace(ccode) == "" {
		return 0, false, nil // 无码 = 未建档，不可安全占用
	}
	p, ok, err := s.st.GetPart(ctx, ccode)
	if err != nil || !ok {
		return 0, ok && err == nil, err
	}
	return p.Available(), true, nil
}

// Triage 用 stock.Store 的只读可用量对需求做 existing/purchase 分诊。见函数体内步骤。
func Triage(ctx context.Context, st stock.Store, schematicRef string, demands []Demand) (*Report, error) {
	return triage(ctx, storeLookup{st}, schematicRef, demands)
}

// triage 是核心逻辑，依赖抽象 lookup 以便脱离真库存单测。
func triage(ctx context.Context, lk lookup, schematicRef string, demands []Demand) (*Report, error) {
	// 1) 去重聚合：同一 C 码优先做键（大小写不敏感）；无 C 码退名称（小写）各并。
	//    数量 ≤ 0 的行直接丢弃（BOM 噪声）。键顺序 = 首次出现序，保证报告稳定。
	type agg struct {
		ccode string
		name  string
		qty   int
	}
	var order []string
	byKey := map[string]*agg{}
	for _, d := range demands {
		if d.Qty <= 0 {
			continue
		}
		cc := strings.ToUpper(strings.TrimSpace(d.Ccode))
		nm := strings.TrimSpace(d.Name)
		key := "c:" + cc
		if cc == "" {
			key = "n:" + strings.ToLower(nm)
		}
		a, ok := byKey[key]
		if !ok {
			a = &agg{ccode: d.Ccode} // 保留原始 C 码大小写入库/展示
			byKey[key] = a
			order = append(order, key)
		}
		a.qty += d.Qty
		if a.name == "" {
			a.name = nm
		}
	}
	if len(order) == 0 {
		return nil, ErrEmptyDemand
	}

	// 2) 逐行只读分诊：命中建档料则可占 min(可用,需求)，其余转采购。无码/未命中整行入 purchase。
	rep := &Report{SchematicRef: schematicRef}
	for _, key := range order {
		a := byKey[key]
		avail, found, err := lk.available(ctx, a.ccode)
		if err != nil {
			return nil, err
		}
		onHand := 0
		if found && avail > 0 {
			onHand = a.qty
			if avail < onHand {
				onHand = avail
			}
		}
		line := Line{
			Ccode:     a.ccode,
			Name:      firstNonEmpty(a.name, a.ccode),
			Qty:       a.qty,
			OnHand:    onHand,
			Shortfall: a.qty - onHand,
		}
		rep.Lines = append(rep.Lines, line)
		rep.TotalDemand += a.qty
		rep.TotalOnHand += onHand
		rep.TotalPurchase += line.Shortfall
	}
	return rep, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
