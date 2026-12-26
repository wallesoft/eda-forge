package edacli

import (
	"context"
	"encoding/json"
)

// 读取侧最前一步：工程快照。M1 阶段尚无 ensureOpen（M2 才建打开/就绪仪式），
// 故 Snapshot 作用在「已加载的会话」上——通常是用户 GUI 已打开的工程（经 Sessions 取）。
// 返回体额外带 readyState：若会话刚 open 完仍在异步加载，read 会拿到空清单，
// readyState != "ready" 即提示上层「工程可能还没加载完」，而非把空结果误当成无内容。

// SchPage 是一张原理图页（uuid 供后续 openDocument 激活、name 供人读与选页）。
type SchPage struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// Schematic 是一张原理图（含其下页面）。Board 是其归属板卡名（可为空）。
type Schematic struct {
	Name  string    `json:"name"`
	Board string    `json:"board"`
	Pages []SchPage `json:"pages"`
}

// Snapshot 是工程信息 + 原理图/图页清单。Project 原样保留（dmt_Project.getCurrentProjectInfo
// 形状未逐字段钉死），避免版本差异导致解析丢字段。
type Snapshot struct {
	ReadyState string          `json:"readyState"`
	Project    json.RawMessage `json:"project"`
	Schematics []Schematic     `json:"schematics"`
}

// snapshotJS 单次 invoke 读齐工程信息、就绪态与原理图清单：
//   - getReadyState 用可选链 + try/catch 兜住（不同版本命名空间或有差异，取不到回 unknown）
//   - getAllSchematicsInfo 返回 s.name / s.parentBoardName / s.page[].{uuid,name}（实测形状）
const snapshotJS = `
let ready = 'unknown';
try { ready = (eda.dmt_Project.getReadyState ? String(await eda.dmt_Project.getReadyState()) : 'unknown'); } catch (e) { ready = 'unknown'; }
const proj = (await eda.dmt_Project.getCurrentProjectInfo()) || {};
const schs = (await eda.dmt_Schematic.getAllSchematicsInfo()) || [];
return {
  readyState: ready,
  project: proj,
  schematics: schs.map(s => ({
    name: s.name || '',
    board: s.parentBoardName || '',
    pages: (s.page || []).map(p => ({ uuid: p.uuid || '', name: p.name || '' })),
  })),
};`

// Snapshot 在指定会话读取工程结构快照。sessionID 为空由 Invoke 护栏直接报错。
func (c *Client) Snapshot(ctx context.Context, sessionID string) (*Snapshot, error) {
	var s Snapshot
	if err := c.InvokeInto(ctx, sessionID, snapshotJS, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// PageCount 返回原理图页面总数（跨所有 schematic）。
func (s *Snapshot) PageCount() int {
	n := 0
	for _, sch := range s.Schematics {
		n += len(sch.Pages)
	}
	return n
}
