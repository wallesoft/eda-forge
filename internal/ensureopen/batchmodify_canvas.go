package ensureopen

import (
	"context"
	"encoding/json"
	"fmt"
)

// jsBatchModifyCanvas 是 canvas 兜底写路径脚本：走「已打开 + 激活目标图页」的会话，
// 先用 getNetlist 建 designator→primitiveId 映射，再逐个 sch_PrimitiveComponent.modify。
// 与 Source 快路径的区别：canvas 依赖当前激活页（故前置 EnsureOpen 仪式）、modify 后
// 不做同源 get 回读（无 verified）。operations 一律走 --args 结构化通道（免拼进 JS 字面量）。
const jsBatchModifyCanvas = `
const ops = (__CLI__.args && __CLI__.args.ops) || [];
const raw = await eda.sch_Netlist.getNetlist();
const nl = typeof raw === 'string' ? JSON.parse(raw) : raw;
const cs = nl.components || {};
const desMap = {};
for (const [k, c] of Object.entries(cs)) {
  const p = (c && c.props) || {};
  const des = p.Designator || k;
  desMap[des] = c.primitiveId || k;
}
const results = [];
for (const op of ops) {
  const pid = desMap[op.designator];
  if (!pid) { results.push({designator: op.designator, prop: op.prop, ok: false, error: '找不到器件'}); continue; }
  try {
    await eda.sch_PrimitiveComponent.modify(pid, {[op.prop]: op.newValue});
    results.push({designator: op.designator, prop: op.prop, newValue: op.newValue, ok: true});
  } catch(e) {
    results.push({designator: op.designator, prop: op.prop, ok: false, error: e.message||String(e)});
  }
}
const done = results.filter(r=>r.ok).length;
return { results, total: results.length, modified: done, failed: results.length - done };`

// BatchModifyCanvas 是 Source 不支持时的兜底写路径（零回归）：复用读侧同一套 EnsureOpen
// 仪式确立「已打开且激活目标图页」的会话，再一次 invoke 逐 op getNetlist 定位 + modify。
// 结果 Path 恒 "canvas"、Verified 恒 false（canvas 无同源回读）。选页不确定时经 EnsureOpen
// 回 *NeedPageSelectionError 交上层反问。
func (m *Manager) BatchModifyCanvas(ctx context.Context, projectPath, pageName string, ops []ModifyOp) (ModifySummary, error) {
	if len(ops) == 0 {
		return ModifySummary{}, fmt.Errorf("批量修改需要至少一个操作")
	}
	session, _, _, err := m.EnsureOpen(ctx, projectPath, pageName)
	if err != nil {
		return ModifySummary{}, err
	}
	argsJSON, err := json.Marshal(map[string]any{"ops": ops})
	if err != nil {
		return ModifySummary{}, fmt.Errorf("序列化操作列表失败: %w", err)
	}
	v, err := m.cli.InvokeWithArgs(ctx, session, jsBatchModifyCanvas, argsJSON, 0)
	if err != nil {
		return ModifySummary{}, fmt.Errorf("canvas 批量修改失败: %w", err)
	}
	var out ModifySummary
	if err := json.Unmarshal(v, &out); err != nil {
		return ModifySummary{}, fmt.Errorf("解析批量修改结果失败: %w", err)
	}
	out.Path = "canvas"
	return out, nil
}

// BatchModify 是写侧统一入口：先用 SourceCapable 能力闸择路——命中走 Source 快路径
// （免激活 + 同源回读校验），否则回落 canvas（复用 EnsureOpen 激活仪式，零回归）。
// 单次操作数上限 100（与私仓契约一致），空列表前置拦截不起任何进程。
func (m *Manager) BatchModify(ctx context.Context, projectPath, pageName string, ops []ModifyOp) (ModifySummary, error) {
	if len(ops) == 0 {
		return ModifySummary{}, fmt.Errorf("批量修改需要至少一个操作")
	}
	if len(ops) > 100 {
		return ModifySummary{}, fmt.Errorf("单次最多 100 条操作，当前 %d", len(ops))
	}
	if m.cli.SourceCapable(ctx) {
		return m.BatchModifySource(ctx, projectPath, pageName, ops)
	}
	return m.BatchModifyCanvas(ctx, projectPath, pageName, ops)
}
