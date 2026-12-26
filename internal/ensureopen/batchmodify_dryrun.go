package ensureopen

import (
	"context"
	"encoding/json"
	"fmt"
)

// 本文件是写侧的「只读预览」（--dry-run）：对标官方选题 #9 的「Dry-Run 预览」护栏——
// 在实际改属性之前，仅读回每个器件的现值并标注「是否会变 / 找不到」，绝不落任何写操作。
// 两条脚本与写侧同源（身份三元组 %q 注入、ops 走 --args 结构化通道），差别只在只 get / 只
// getNetlist、不调 update / modify。真机端到端与写侧同归任务 214。

// jsPreviewModifySource 只读预览 Source 快路径：逐 op get(designator) 取现值，绝不 update。
const jsPreviewModifySource = `
const ops = (__CLI__.args && __CLI__.args.ops) || [];
const id = { projectId: %q, schematicName: %q, pageName: %q };
const results = [];
for (const op of ops) {
  try {
    const g = await eda.sch_SourcePrimitiveComponent.get(Object.assign({}, id, { designator: op.designator }));
    if (!g || !g.ok || !g.value || !g.value.primitiveId) { results.push({ designator: op.designator, prop: op.prop, ok: false, error: '找不到器件' }); continue; }
    const cur = g.value.properties ? g.value.properties[op.prop] : undefined;
    results.push({ designator: op.designator, prop: op.prop, newValue: op.newValue, current: cur, willChange: cur !== op.newValue, ok: true, readback: cur });
  } catch (e) {
    results.push({ designator: op.designator, prop: op.prop, ok: false, error: e.message || String(e) });
  }
}
const changes = results.filter(r => r.ok && r.willChange).length;
return { results, total: results.length, modified: changes, failed: results.filter(r => !r.ok).length, path: 'source' };`

// jsPreviewModifyCanvas 只读预览 canvas 兜底：getNetlist 建 designator→props 映射报现值，绝不 modify。
const jsPreviewModifyCanvas = `
const ops = (__CLI__.args && __CLI__.args.ops) || [];
const raw = await eda.sch_Netlist.getNetlist();
const nl = typeof raw === 'string' ? JSON.parse(raw) : raw;
const cs = nl.components || {};
const desMap = {};
const propMap = {};
for (const [k, c] of Object.entries(cs)) {
  const p = (c && c.props) || {};
  const des = p.Designator || k;
  desMap[des] = c.primitiveId || k;
  propMap[des] = p;
}
const results = [];
for (const op of ops) {
  if (!desMap[op.designator]) { results.push({ designator: op.designator, prop: op.prop, ok: false, error: '找不到器件' }); continue; }
  const cur = propMap[op.designator] ? propMap[op.designator][op.prop] : undefined;
  results.push({ designator: op.designator, prop: op.prop, newValue: op.newValue, current: cur, willChange: cur !== op.newValue, ok: true, readback: cur });
}
const changes = results.filter(r => r.ok && r.willChange).length;
return { results, total: results.length, modified: changes, failed: results.filter(r => !r.ok).length };`

// BatchModifySourceDryRun 预览 Source 路线的批量改（只读，不写）。先解身份三元组再一次
// invoke 逐 op get 取现值；Path 恒 "source"，modified = 将变更条数、failed = 找不到条数。
func (m *Manager) BatchModifySourceDryRun(ctx context.Context, projectPath, pageName string, ops []ModifyOp) (ModifySummary, error) {
	if len(ops) == 0 {
		return ModifySummary{}, fmt.Errorf("批量修改需要至少一个操作")
	}
	session, id, err := m.ResolveSourceIdentity(ctx, projectPath, pageName)
	if err != nil {
		return ModifySummary{}, err
	}
	argsJSON, err := json.Marshal(map[string]any{"ops": ops})
	if err != nil {
		return ModifySummary{}, fmt.Errorf("序列化操作列表失败: %w", err)
	}
	code := fmt.Sprintf(jsPreviewModifySource, id.ProjectID, id.SchematicName, id.PageName)
	v, err := m.cli.InvokeWithArgs(ctx, session, code, argsJSON, 0)
	if err != nil {
		return ModifySummary{}, fmt.Errorf("Source 预览失败: %w", err)
	}
	var out ModifySummary
	if err := json.Unmarshal(v, &out); err != nil {
		return ModifySummary{}, fmt.Errorf("解析预览结果失败: %w", err)
	}
	out.Path = "source"
	return out, nil
}

// BatchModifyCanvasDryRun 预览 canvas 路线的批量改（只读，不写）：复用 EnsureOpen 激活
// 目标页（getNetlist 需当前激活页），再一次 invoke getNetlist 建映射报现值；Path 恒 "canvas"。
func (m *Manager) BatchModifyCanvasDryRun(ctx context.Context, projectPath, pageName string, ops []ModifyOp) (ModifySummary, error) {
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
	v, err := m.cli.InvokeWithArgs(ctx, session, jsPreviewModifyCanvas, argsJSON, 0)
	if err != nil {
		return ModifySummary{}, fmt.Errorf("canvas 预览失败: %w", err)
	}
	var out ModifySummary
	if err := json.Unmarshal(v, &out); err != nil {
		return ModifySummary{}, fmt.Errorf("解析预览结果失败: %w", err)
	}
	out.Path = "canvas"
	return out, nil
}

// BatchModifyDryRun 是 --dry-run 的统一入口：与 BatchModify 同能力闸择路（Source 优先、
// 否则 canvas），但全程只读预览不写。用于改前确认现值与影响面（事务护栏的「预览」一环）。
func (m *Manager) BatchModifyDryRun(ctx context.Context, projectPath, pageName string, ops []ModifyOp) (ModifySummary, error) {
	if len(ops) == 0 {
		return ModifySummary{}, fmt.Errorf("批量修改需要至少一个操作")
	}
	if len(ops) > 100 {
		return ModifySummary{}, fmt.Errorf("单次最多 100 条操作，当前 %d", len(ops))
	}
	if m.cli.SourceCapable(ctx) {
		return m.BatchModifySourceDryRun(ctx, projectPath, pageName, ops)
	}
	return m.BatchModifyCanvasDryRun(ctx, projectPath, pageName, ops)
}
