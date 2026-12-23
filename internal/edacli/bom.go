package edacli

import (
	"context"
	"sort"
)

// BOM 提取入口：从当前激活原理图的网表聚合出结构化物料清单（元件、位号、封装、C 码）。
// token 红线同 summarize——聚合与截样在 invoke 的 JS 侧就地完成，只回紧凑清单（不含网络连接，
// 那是 summarize/netlist 的职责），Go 侧再套一道防御性预算。与网表摘要互补：netlist 关心拓扑，
// BOM 关心「买了什么、贴在哪」。

// BomItem 是一行聚合物料：同一 C 码（无则退位号）归并后的结果。
// Designators 是该产品覆盖的全部位号（升序，可溯源），Qty 是需求数量（=位号数）。
type BomItem struct {
	Ccode       string   `json:"ccode"` // 嘉立创 C 码；空 = 未编码（采购需补）
	Designators []string `json:"designators"`
	Value       string   `json:"value"`
	Footprint   string   `json:"fp"`
	Qty         int      `json:"qty"`
}

// Bom 是进程内聚合后的物料清单（非原文）。字段与 jsBomExtract 返回体一一对应。
type Bom struct {
	Items      []BomItem `json:"items"`
	ItemCount  int       `json:"itemCount"`  // 聚合后总行数（可能 > 样本）
	CodedCount int       `json:"codedCount"` // 带 C 码的行数，供下游分诊现用
	Truncated  bool      `json:"truncated"`  // 样本是否被截（JS 侧或 Go 侧收敛均置位）
}

// jsBomExtract 在 EDA 进程内解析网表并按 C 码聚合：命中同一 C 码的位号归并成一行，
// 未编码的退用位号作键（各成一行，避免把不同的无码料错误合并）。位号升序便于溯源，
// 行序按「有码优先 + C 码 + 首位置号」稳定排序，结果可复现。C 码兼容多个常见属性名。
const jsBomExtract = `
const raw = await eda.sch_Netlist.getNetlist();
const nl = typeof raw === 'string' ? JSON.parse(raw) : raw;
const byKey = {};
const cs = nl.components || {};
for (const [k, c] of Object.entries(cs)) {
  const p = (c && c.props) || {};
  const des = p.Designator || k;
  const cc = p['Supplier #JLCPCB'] || p['LCSC'] || p['C#'] || p['Supplier #LCSC'] || '';
  const key = cc || ('@' + des);
  if (!byKey[key]) byKey[key] = { ccode: cc, designators: [], value: p.Value || p.Name || '', fp: p.Footprint || '', qty: 0 };
  byKey[key].designators.push(des);
  byKey[key].qty++;
}
let items = Object.values(byKey);
for (const it of items) { it.designators.sort(); }
items.sort((a, b) => {
  if (!!a.ccode !== !!b.ccode) { return a.ccode ? -1 : 1; }
  if (a.ccode !== b.ccode) { return a.ccode < b.ccode ? -1 : 1; }
  return (a.designators[0] || '') < (b.designators[0] || '') ? -1 : 1;
});
const coded = items.filter(it => it.ccode).length;
return { items: items.slice(0, 200), itemCount: items.length, codedCount: coded, truncated: items.length > 200 };`

// bomMaxItems 是 BOM 行数的硬预算（与 JS 侧截样一致，作为跨进程前的最后一道闸）。
const bomMaxItems = 200

// Bom 在指定会话读取当前激活原理图的聚合物料清单。图页未激活时官方回 DOCUMENT_NOT_ACTIVE，
// 由 invoke 护栏可读化上抛；配合 ensureopen 先激活再读取。
func (c *Client) Bom(ctx context.Context, sessionID string) (*Bom, error) {
	var b Bom
	if err := c.InvokeInto(ctx, sessionID, jsBomExtract, &b); err != nil {
		return nil, err
	}
	b.EnforceBudget()
	return &b, nil
}

// EnforceBudget 是 Go 侧防御性收敛：即便 JS 已截样，仍按预算再切一刀并置 Truncated，
// 保证跨进程进调用方的 BOM 行数有硬上限。ItemCount/CodedCount 仍反映全量聚合结果，
// 仅 Items 样本受截，调用方据 Truncated 判断需否分页/放宽。
func (b *Bom) EnforceBudget() {
	if len(b.Items) > bomMaxItems {
		b.Items = b.Items[:bomMaxItems]
		b.Truncated = true
	}
}

// SortDesignators 保证每行位号升序（JS 侧已排，Go 侧兜底防结构漂移），便于稳定展示与 diff。
func (b *Bom) SortDesignators() {
	for i := range b.Items {
		sort.Strings(b.Items[i].Designators)
	}
}
