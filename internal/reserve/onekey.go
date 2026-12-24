package reserve

import (
	"context"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// ReserveResult 是一键预约的产出：分诊报告 + 本次成功冻结的预约 ID。
type ReserveResult struct {
	Report    *Report
	FrozenIDs []int64 // existing 行落成的 reserved 预约 ID；purchase 行不占库存故不在其中
}

// Reserve 是「画完图一键落库存预约」的编排入口：把已抽取好的 Bom 直接分诊，再把其中可用库存
// 能覆盖的部分（existing 行）逐条冻结成 reserved 预约，返回分诊报告与预约 ID 列表。
//
// 它把 M4 四片（bom.extract → Triage → FreezeReport）收成一次调用：调用方只需给出原理图归属
// （schematicRef）与可选项目（projectID，0=未归组走上层兜底），即可得到「哪些已占、哪些需购」。
// purchase 缺口只体现在 Report 里供后续采购流程消费，不占库存。冻结中途失败时 FreezeReport 已
// 保证回滚（无半套占用），此处原样上抛错误。空 BOM 返回 ErrEmptyDemand。
func (m *Machine) Reserve(ctx context.Context, bom *edacli.Bom, schematicRef string, projectID int) (*ReserveResult, error) {
	rep, err := Triage(ctx, m.st, schematicRef, DemandsFromBom(bom))
	if err != nil {
		return nil, err
	}
	ids, err := m.FreezeReport(ctx, rep, projectID)
	if err != nil {
		return nil, err
	}
	return &ReserveResult{Report: rep, FrozenIDs: ids}, nil
}
