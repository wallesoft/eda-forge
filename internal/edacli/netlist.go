package edacli

import (
	"context"
	"encoding/json"
	"strings"
)

// 读侧下钻入口：网表切片。summarize 答「整板长什么样」，netlist 答「某一个点」——
// 一次只查一条网络连了哪些 pin，或一个器件的各 pin 接到哪些网络。
//
// token 红线：绝不用本工具回原样网表（玩具板 getNetlist 即 ~90KB）。三个过滤态都在
// JS 侧就地收敛：无 net 且无 designator → 只回结构自检（顶层键/器件数/pin 总数）；
// net → pin 清单截样 ≤300；designator → 该器件 props + 各 pin→网络。
//
// 注入防护：net/designator 来自上层（可能是模型输出，不可信）。这里不把值拼进 JS
// 字面量，而是走 InvokeWithArgs 的 --args 结构化通道（官方：必须是 JSON 对象，代码内
// 经 __CLI__.args 读取），从根上免掉字符串拼接注入面。

// NetPin 是「某网络上的一个 pin」：位号 + 引脚号 + 引脚名。
type NetPin struct {
	Designator string `json:"designator"`
	Pin        string `json:"pin"`
	PinName    string `json:"pinName"`
}

// NetlistResult 是下钻返回的统一自描述体，按 Mode 取对应字段（其余留空）。
type NetlistResult struct {
	// mode：overview（自检）| net（网络 pin 清单）| component（器件连接）。
	Mode string `json:"mode"`

	// overview 态。
	Hint      string   `json:"hint,omitempty"`
	TopKeys   []string `json:"topKeys,omitempty"`
	CompCount int      `json:"compCount,omitempty"`
	PinTotal  int      `json:"pinTotal,omitempty"`

	// net 态。
	Net      string   `json:"net,omitempty"`
	PinCount int      `json:"pinCount,omitempty"`
	Pins     []NetPin `json:"pins,omitempty"`

	// component 态。
	Designator  string            `json:"designator,omitempty"`
	Props       map[string]any    `json:"props,omitempty"`
	Connections map[string]string `json:"connections,omitempty"` // pin→网络名

	Error string `json:"error,omitempty"` // 位号/网络查无等可读错误
}

// jsNetlistDrill 在 EDA 进程内按 __CLI__.args.net / __CLI__.args.designator 分派三态，
// 只回切片不回原文。命名空间差异（pinInfoMap/pininfoMap）与 string/object 两种 pin 值
// 形态都在 JS 里兜住。
const jsNetlistDrill = `
const a = (typeof __CLI__ !== 'undefined' && __CLI__.args) || {};
const net = a.net || '';
const designator = a.designator || '';
const raw = await eda.sch_Netlist.getNetlist();
const nl = typeof raw === 'string' ? JSON.parse(raw) : raw;
const cs = nl.components || {};
const pinOf = (info) => typeof info === 'string' ? info : ((info && (info.net || info.name)) || '');
if (!net && !designator) {
  let pinTotal = 0;
  for (const c of Object.values(cs)) {
    const pim = (c && (c.pinInfoMap || c.pininfoMap)) || {};
    pinTotal += Object.keys(pim).length;
  }
  return { mode: 'overview', hint: '需带 net 或 designator 下钻；整板理解请用 summarize',
    topKeys: Object.keys(nl), compCount: Object.keys(cs).length, pinTotal: pinTotal };
}
if (net) {
  const hits = [];
  for (const [k, c] of Object.entries(cs)) {
    const p = (c && c.props) || {};
    const pim = (c && (c.pinInfoMap || c.pininfoMap)) || {};
    for (const [pn, info] of Object.entries(pim)) {
      if (pinOf(info) === net) hits.push({ designator: p.Designator || k, pin: pn, pinName: (info && info.name) || pn });
    }
  }
  return { mode: 'net', net: net, pinCount: hits.length, pins: hits.slice(0, 300) };
}
for (const [k, c] of Object.entries(cs)) {
  const p = (c && c.props) || {};
  if ((p.Designator || k) !== designator) { continue; }
  const pim = (c && (c.pinInfoMap || c.pininfoMap)) || {};
  const connections = {};
  for (const [pn, info] of Object.entries(pim)) { connections[pn] = pinOf(info); }
  return { mode: 'component', designator: designator, props: p, connections: connections };
}
return { mode: 'component', designator: designator, error: '找不到位号' };`

// Netlist 在指定会话按 net 或 designator 下钻读取网表切片。二者都空时返回 overview 自检态
// （非原文），据以判断结构并引导补参。M1 尚无 ensureOpen，作用于已打开且已激活图页的会话；
// 图页未激活时官方回 DOCUMENT_NOT_ACTIVE，由 invoke 护栏可读化上抛（完整激活仪式于 M2 补齐）。
func (c *Client) Netlist(ctx context.Context, sessionID, net, designator string) (*NetlistResult, error) {
	net = strings.TrimSpace(net)
	designator = strings.TrimSpace(designator)
	args, err := json.Marshal(map[string]string{"net": net, "designator": designator})
	if err != nil {
		return nil, err
	}
	v, err := c.InvokeWithArgs(ctx, sessionID, jsNetlistDrill, args, DefaultInvokeTimeoutMS)
	if err != nil {
		return nil, err
	}
	var r NetlistResult
	if err := json.Unmarshal(v, &r); err != nil {
		return nil, err
	}
	return &r, nil
}
