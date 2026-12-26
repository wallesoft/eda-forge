package ensureopen

import (
	"context"
	"encoding/json"
	"fmt"
)

// ModifyOp 一个 Source 快路径批量改属性操作：按位号（designator）定位器件、把某属性
// 改成新值。operations 是用户数据，一律走 --args 结构化通道传入（免拼进 JS 字面量）。
type ModifyOp struct {
	Designator string `json:"designator"`
	Prop       string `json:"prop"`
	NewValue   string `json:"newValue"`
}

// ModifyResult 单个操作的执行 + 同源回读校验结果。
type ModifyResult struct {
	Designator string `json:"designator"`
	Prop       string `json:"prop"`
	NewValue   string `json:"newValue,omitempty"`
	OK         bool   `json:"ok"`
	Verified   bool   `json:"verified"`
	Readback   any    `json:"readback,omitempty"`
	Error      string `json:"error,omitempty"`
	// 以下两字段仅供 --dry-run 预览路径填充（写侧不填→零值）。
	Current    any  `json:"current,omitempty"`    // 改前现值（dry-run 读回）
	WillChange bool `json:"willChange,omitempty"` // 现值 != 新值 → 本次将实际变更
}

// ModifySummary 一次批量改的聚合结果（Path 恒 "source"，供上层与 canvas 路径统一消费）。
type ModifySummary struct {
	Results  []ModifyResult `json:"results"`
	Total    int            `json:"total"`
	Modified int            `json:"modified"`
	Failed   int            `json:"failed"`
	Path     string         `json:"path"`
}

// jsBatchModifySource 是写侧 Source 快路径脚本：对每个 op 走
// get(designator)→取 primitiveId→update(primitiveId,properties)→get 回读校验。
// 本机大陆版两条硬事实（真机定档，勿信文档默认）：
//  1. 无可用 persist 屏障（waitForPersistReady / getPersistState 运行时 undefined）
//     → 用「写后立即同源 get(designator) 回读」替代（实测写后即时读到新值）。
//  2. update 强制 primitiveId（designator 只 get 侧接受）→ 必须先 get 拿 id。
//
// 身份三元组经 %q 注入（来自枚举后、受信）；operations 经 __CLI__.args 结构化通道传入。
const jsBatchModifySource = `
const ops = (__CLI__.args && __CLI__.args.ops) || [];
const id = { projectId: %q, schematicName: %q, pageName: %q };
const results = [];
for (const op of ops) {
  try {
    const g = await eda.sch_SourcePrimitiveComponent.get(Object.assign({}, id, { designator: op.designator }));
    if (!g || !g.ok || !g.value || !g.value.primitiveId) { results.push({ designator: op.designator, prop: op.prop, ok: false, verified: false, error: '找不到器件' }); continue; }
    const props = {}; props[op.prop] = op.newValue;
    const wr = await eda.sch_SourcePrimitiveComponent.update(Object.assign({}, id, { primitiveId: g.value.primitiveId, properties: props }));
    if (!wr || !wr.ok) { const e = (wr && wr.error) || {}; results.push({ designator: op.designator, prop: op.prop, ok: false, verified: false, error: (e.code ? e.code + ': ' : '') + (e.message || 'update 失败') }); continue; }
    const chk = await eda.sch_SourcePrimitiveComponent.get(Object.assign({}, id, { designator: op.designator }));
    const got = chk && chk.value && chk.value.properties ? chk.value.properties[op.prop] : undefined;
    results.push({ designator: op.designator, prop: op.prop, newValue: op.newValue, ok: true, verified: got === op.newValue, readback: got });
  } catch (e) {
    results.push({ designator: op.designator, prop: op.prop, ok: false, verified: false, error: e.message || String(e) });
  }
}
const done = results.filter(r => r.ok).length;
return { results, total: results.length, modified: done, failed: results.length - done, path: 'source' };`

// BatchModifySource 走 Source 快路径批量改器件属性（sourceCapable 命中时由上层选用）。
// 先解析身份三元组（复用 ResolveSourceIdentity，免图页激活），再一次 invoke 跑完每个
// op 的 get→update→get 同源回读校验；返回聚合结果，Path 恒 "source"。
// 单个 op 失败只记入该条 result（不影响其余），只有整体 invoke 失败才回 error。
func (m *Manager) BatchModifySource(ctx context.Context, projectPath, pageName string, ops []ModifyOp) (ModifySummary, error) {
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
	// 身份三元组来自枚举后、%q 注入受信；ops 走 --args 通道，不进 --code。
	code := fmt.Sprintf(jsBatchModifySource, id.ProjectID, id.SchematicName, id.PageName)
	// timeoutMS=0 → InvokeWithArgs 回落默认内层超时（30s），外层再兜 slack。
	v, err := m.cli.InvokeWithArgs(ctx, session, code, argsJSON, 0)
	if err != nil {
		return ModifySummary{}, fmt.Errorf("Source 批量修改失败: %w", err)
	}
	var out ModifySummary
	if err := json.Unmarshal(v, &out); err != nil {
		return ModifySummary{}, fmt.Errorf("解析批量修改结果失败: %w", err)
	}
	out.Path = "source"
	return out, nil
}
