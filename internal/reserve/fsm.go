package reserve

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wallesoft/eda-forge/internal/stock"
)

// ErrBadTransition 表示对预约行请求了当前状态不允许的迁移（如对未冻结行实扣、对已释放行红冲）。
var ErrBadTransition = errors.New("非法的预约状态迁移")

// Machine 在 stock.Store 之上组合「冻结 →（实扣 | 释放）」与「实扣 →（红冲）」的占用一致性状态机。
//
// 记账口径（Available = Stock − Frozen）：
//
//	Freeze(q)    reserved:   Frozen += q                 // 占用可用，尚未出库
//	Commit       committed:  Stock  -= q; Frozen -= q    // 投产实扣：总量降、占用结转，可用不变
//	Release      released:   Frozen -= q                 // 未实扣前撤销：归还占用，可用回升
//	Reverse      reversed:   Stock  += q                 // 红冲已实扣：把出库量补回总库存
//
// 沿 reserved→committed→reversed 或 reserved→released 走完一圈，Part 精确还原到冻结前，
// 从而满足验收的「三态流转占用一致 / 红冲可撤销还原 / 无孤儿占用」。非法迁移一律先拒后动（读回
// 当前态校验），改态失败即回退库存副作用，绝不留下「状态动了库存没动」或反反之的半吊子。
//
// 注意：本层用 MemStore 语义等价地演示不变量；真库并发下的跨行原子事务留 M4 片5 经
// SQLStore.DB().Begin 收口。单条操作的「读—改—写」在此尽量成对，失败路径显式回补。
type Machine struct{ st stock.Store }

// NewMachine 绑定一个库存后端。
func NewMachine(st stock.Store) *Machine { return &Machine{st: st} }

// Freeze 冻结一条 existing 需求：建 reserved 预约并把该料 Frozen 加上 qty（占用可用）。
// 未建档、无 C 码、qty≤0 或可用不足（ErrInsufficientStock）均在改动前拒绝，保证无孤儿占用。
func (m *Machine) Freeze(ctx context.Context, r stock.Reservation) (int64, error) {
	if strings.TrimSpace(r.Ccode) == "" {
		return 0, errors.New("冻结需指定 C 码（未编码料应走采购，不占库存）")
	}
	if r.Qty <= 0 {
		return 0, errors.New("冻结数量必须为正")
	}
	p, ok, err := m.st.GetPart(ctx, r.Ccode)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("%w: 物料 %s 未建档", stock.ErrNotFound, r.Ccode)
	}
	if p.Available() < r.Qty {
		return 0, stock.ErrInsufficientStock
	}
	// 先加冻结，再落预约；若预约写入失败则回退冻结，避免「有冻结无预约」的孤儿占用。
	held := p
	held.Frozen += r.Qty
	if err := m.st.UpsertPart(ctx, held); err != nil {
		return 0, err
	}
	r.State = stock.ResReserved
	id, err := m.st.AddReservation(ctx, r)
	if err != nil {
		_ = m.st.UpsertPart(ctx, p) // 回退冻结
		return 0, err
	}
	return id, nil
}

// Commit 投产实扣：reserved → committed。同一条预约的量由「冻结占用」转为「实际出库」——
// Stock 与 Frozen 成对减 qty，可用不变（物料已离架）。非 reserved 态拒绝。
func (m *Machine) Commit(ctx context.Context, id int64) error {
	return m.transition(ctx, id, stock.ResReserved, stock.ResCommitted, -1, -1)
}

// Release 撤销未实扣：reserved → released。归还冻结占用（Frozen 减 qty），总库存不变。非 reserved 态拒绝。
func (m *Machine) Release(ctx context.Context, id int64) error {
	return m.transition(ctx, id, stock.ResReserved, stock.ResReleased, 0, -1)
}

// Reverse 红冲已实扣：committed → reversed。把出库量补回总库存（Stock 加 qty）；Frozen 不变
// （实扣时占用已随出库结转）。非 committed 态拒绝，从而不会把未出库的冻结量错误回补成双份库存。
func (m *Machine) Reverse(ctx context.Context, id int64) error {
	return m.transition(ctx, id, stock.ResCommitted, stock.ResReversed, 1, 0)
}

// transition 是三个迁移的公共骨架：读回预约校验当前态==from，套用库存副作用（dStock/dFrozen 为
// 各乘 ±qty），再落 to 态；改态失败则反向回补库存，维持占用一致。
func (m *Machine) transition(ctx context.Context, id int64, from, to stock.ResState, dStock, dFrozen int) error {
	r, ok, err := m.st.GetReservation(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return stock.ErrNotFound
	}
	if r.State != from {
		return ErrBadTransition
	}
	if err := m.adjustPart(ctx, r.Ccode, dStock*r.Qty, dFrozen*r.Qty); err != nil {
		return err
	}
	if err := m.st.SetReservationState(ctx, id, to); err != nil {
		// 改态失败：把刚套用的库存副作用反向回补，避免「库存动了状态没动」。
		_ = m.adjustPart(ctx, r.Ccode, -dStock*r.Qty, -dFrozen*r.Qty)
		return err
	}
	return nil
}

// adjustPart 读—改—写某料的 Stock/Frozen；任一维度被改到负数即视为不变量破坏并拒绝（无负库存）。
func (m *Machine) adjustPart(ctx context.Context, ccode string, dStock, dFrozen int) error {
	if dStock == 0 && dFrozen == 0 {
		return nil
	}
	p, ok, err := m.st.GetPart(ctx, ccode)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: 物料 %s 未建档", stock.ErrNotFound, ccode)
	}
	p.Stock += dStock
	p.Frozen += dFrozen
	if p.Stock < 0 || p.Frozen < 0 {
		return stock.ErrInsufficientStock
	}
	return m.st.UpsertPart(ctx, p)
}

// FreezeReport 把一次分诊报告的所有 existing 行（OnHand>0）逐条冻结，返回预约 ID。
// 采用全有或全无：任一行冻结失败（如并发下可用已变），回滚本次已成功冻结的行，避免半套占用。
func (m *Machine) FreezeReport(ctx context.Context, rep *Report, projectID int) ([]int64, error) {
	if rep == nil {
		return nil, errors.New("空分诊报告")
	}
	var done []int64
	for _, l := range rep.Existing() {
		if l.OnHand <= 0 {
			continue
		}
		id, err := m.Freeze(ctx, stock.Reservation{
			ProjectID: projectID, SchematicRef: rep.SchematicRef, Ccode: l.Ccode, Qty: l.OnHand,
		})
		if err != nil {
			for _, rid := range done { // 回滚本次已冻结行（释放归还占用）
				_ = m.Release(ctx, rid)
			}
			return nil, err
		}
		done = append(done, id)
	}
	return done, nil
}
