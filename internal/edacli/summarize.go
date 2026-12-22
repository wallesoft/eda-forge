package edacli

import (
	"context"
	"sort"
)

// 整板理解入口：网表摘要。token 红线（实测玩具级板 getNetlist 原样即 ~90KB、真板再乘
// 数倍）——裁剪在 invoke 的 JS 侧就地完成，大原文根本不跨进程回传；Go 侧再套一道
// 防御性预算（万一某版本 JS 结构漂移导致回包偏大，也在进入调用方前收敛）。

// CompRow 是一行器件摘要：位号 d、名称 name、封装 fp、引脚数 pins。
type CompRow struct {
	Designator string `json:"d"`
	Name       string `json:"name"`
	Footprint  string `json:"fp"`
	Pins       int    `json:"pins"`
}

// Summary 是进程内裁剪后的整板摘要（非原文）。字段与 jsSummarize 返回体一一对应。
type Summary struct {
	CompCount       int                 `json:"compCount"`
	Comps           []CompRow           `json:"comps"`
	CompsTruncated  bool                `json:"compsTruncated"`
	NetCount        int                 `json:"netCount"`
	NetsSample      map[string][]string `json:"netsSample"`
	NetsSampled     int                 `json:"netsSampled"`
	TopKeys         []string            `json:"topKeys"` // 结构自检：官方网表顶层键，防无声错算
	PinnedCompsZero int                 `json:"pinnedCompsZero"`

	Truncated bool `json:"truncated,omitempty"` // Go 侧防御性收敛标记
}

// jsSummarize 在 EDA 进程内解析网表并聚合：器件表 + net→pins，各自截样（器件 ≤150、
// 网络 ≤50、每网络 pin ≤40），只回摘要 JSON。components 的 pin 连接在 pinInfoMap/pininfoMap。
const jsSummarize = `
const raw = await eda.sch_Netlist.getNetlist();
const nl = typeof raw === 'string' ? JSON.parse(raw) : raw;
const comps = [];
const netMap = {};
const cs = nl.components || {};
for (const [k, c] of Object.entries(cs)) {
  const p = (c && c.props) || {};
  const des = p.Designator || k;
  const row = { d: des, name: p.Name || '', fp: p.Footprint || '', pins: 0 };
  const pim = (c && (c.pinInfoMap || c.pininfoMap)) || {};
  for (const [pn, info] of Object.entries(pim)) {
    row.pins++;
    const net = typeof info === 'string' ? info : ((info && (info.net || info.name)) || '');
    if (net) { (netMap[net] = netMap[net] || []).push(des + ':' + pn); }
  }
  comps.push(row);
}
const netNames = Object.keys(netMap).sort();
const netsSample = {};
for (const n of netNames.slice(0, 50)) { netsSample[n] = netMap[n].slice(0, 40); }
return {
  compCount: comps.length,
  comps: comps.slice(0, 150),
  compsTruncated: comps.length > 150,
  netCount: netNames.length,
  netsSample: netsSample,
  netsSampled: Math.min(50, netNames.length),
  topKeys: Object.keys(nl),
  pinnedCompsZero: comps.filter(r => r.pins === 0).length
};`

// 摘要硬预算（与 JS 侧截样一致，作为跨进程前的最后一道闸）。
const (
	summarizeMaxComps = 150
	summarizeMaxNets  = 50
)

// Summarize 在指定会话读取当前激活原理图的整板摘要。M1 尚无 ensureOpen，作用于已打开且
// 已激活图页的会话；图页未激活时官方回 DOCUMENT_NOT_ACTIVE，由 invoke 护栏可读化上抛。
func (c *Client) Summarize(ctx context.Context, sessionID string) (*Summary, error) {
	var s Summary
	if err := c.InvokeInto(ctx, sessionID, jsSummarize, &s); err != nil {
		return nil, err
	}
	s.EnforceBudget()
	return &s, nil
}

// EnforceBudget 是 Go 侧防御性收敛：即便 JS 已截样，仍按预算再切一刀并置 Truncated，
// 保证跨进程进调用方的摘要体量有硬上限（网络样本按键名排序后截断，结果稳定可复现）。
func (s *Summary) EnforceBudget() {
	if len(s.Comps) > summarizeMaxComps {
		s.Comps = s.Comps[:summarizeMaxComps]
		s.CompsTruncated = true
		s.Truncated = true
	}
	if len(s.NetsSample) > summarizeMaxNets {
		keys := make([]string, 0, len(s.NetsSample))
		for k := range s.NetsSample {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		trimmed := make(map[string][]string, summarizeMaxNets)
		for _, k := range keys[:summarizeMaxNets] {
			trimmed[k] = s.NetsSample[k]
		}
		s.NetsSample = trimmed
		s.NetsSampled = summarizeMaxNets
		s.Truncated = true
	}
}

// NetList 返回样本网络名（按键升序），便于人读展示。
func (s *Summary) NetList() []string {
	keys := make([]string, 0, len(s.NetsSample))
	for k := range s.NetsSample {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
