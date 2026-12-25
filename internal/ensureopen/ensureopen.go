// Package ensureopen 承载 EDA 读/写侧的「仪式底座」：在真正调用 eda.* 之前，
// 先把一个可复用的会话确立到「已打开且可读」的状态。官方 CLI 的会话与加载有两道
// 强制闸——open 返回 sessionId 只代表窗口建立（内容异步加载）、图页未激活时读取直接
// 报 DOCUMENT_NOT_ACTIVE——跳过任一道都会静默拿到空结果。本包把这套时序收敛成一个入口。
//
// M2 仪式底座逐步落地：resolveSession 会话复用/新建（片1）· WaitReady 工程就绪轮询（片2）·
// ListPages/ActivatePage 图页激活（片3）· WaitPages 枚举水合轮询（片4）·
// EnsureOpen 端到端仪式链组合 + 选页策略（片5，M2 收口）。
package ensureopen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// Manager 承载会话复用缓存，使同一工程在多次调用间只 open 一次。并发安全。
// 生命周期与一个 edacli.Client 绑定（一次 EDA 定位）。
type Manager struct {
	cli   *edacli.Client
	mu    sync.Mutex
	cache map[string]string // key：归一化工程路径 或 "user" → sessionId

	// 就绪轮询节奏（默认取真值；单测调小避免真等）。预算须 < edacli.CallTimeout，
	// 给每轮 invoke 留足返回时间。
	pollInterval time.Duration
	readyBudget  time.Duration
}

// 就绪轮询默认节奏：1s 间隔、40s 总预算（实测 open 返回后工程仍异步加载数秒）。
const (
	defaultPollInterval = time.Second
	defaultReadyBudget  = 40 * time.Second
)

// New 用一个已定位的 edacli.Client 构造 Manager。
func New(cli *edacli.Client) *Manager {
	return &Manager{
		cli:          cli,
		cache:        make(map[string]string),
		pollInterval: defaultPollInterval,
		readyBudget:  defaultReadyBudget,
	}
}

// CLI 暴露底层 client，供同包后续片（就绪/激活仪式）与调用方复用。
func (m *Manager) CLI() *edacli.Client { return m.cli }

// ResolveSession 解析出一个可用 sessionId：
//   - projectPath 为空 = 「解读用户当前 GUI 工程」：取 origin=user 且 alive 的会话（其次任意
//     Path 为空的存活会话），只读不代开；找不到即回可读错误引导用户先打开工程。
//   - projectPath 非空 = 指定工程：先校验文件存在，再在存活会话里按归一化路径匹配复用；
//     无匹配才 open --path 新建，并把 sessionId 记入缓存。
//
// 返回的 sessionId 仅代表会话建立，尚未过就绪/激活闸——完整可读仪式见后续片。
func (m *Manager) ResolveSession(ctx context.Context, projectPath string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := "user"
	want := "" // 归一化后的目标路径；空 = 当前工程模式
	abs := ""  // 原始大小写的绝对路径，供 open 使用（避免大小写敏感 FS 上开错）
	if strings.TrimSpace(projectPath) != "" {
		a, err := filepath.Abs(projectPath)
		if err != nil {
			return "", fmt.Errorf("工程路径无效 %s: %w", projectPath, err)
		}
		if fi, err := os.Stat(a); err != nil || fi.IsDir() {
			return "", fmt.Errorf("工程文件不存在: %s", a)
		}
		abs = a
		key, want = normPath(a), normPath(a)
	}

	sessions, err := m.cli.Sessions(ctx)
	if err != nil {
		return "", fmt.Errorf("枚举会话失败: %w", err)
	}
	for _, s := range sessions {
		if s.Status != "alive" {
			continue
		}
		if want == "" {
			// 当前工程模式：优先用户 GUI 窗口，其次任意 Path 未知的存活会话。
			if s.Origin == "user" || s.Path == nil {
				m.cache[key] = s.SessionID
				return s.SessionID, nil
			}
			continue
		}
		if s.Path != nil && normPath(*s.Path) == want {
			m.cache[key] = s.SessionID
			return s.SessionID, nil
		}
	}

	if want == "" {
		return "", fmt.Errorf("EDA 编辑器里没有打开的工程——请先在 EDA 中打开工程，或指定 projectPath")
	}
	// 无存活匹配：开一个新会话（用户可能刚关过窗口，或这是首次打开该工程）。
	sid, err := m.cli.Open(ctx, abs)
	if err != nil {
		return "", err
	}
	m.cache[key] = sid
	return sid, nil
}

// jsReadyState 探针工程加载态（闸一）。open 返回 sessionId 只代表窗口建立，工程内容
// 仍在异步加载，早期会返 notLoaded/loading，就绪后才是 ready。
const jsReadyState = `return await eda.dmt_Project.getReadyState()`

// WaitReady 轮询工程加载到 ready（读取侧第一道闸）。禁用固定 sleep——加载耗时随工程
// 大小波动，只有轮询 getReadyState 能可靠判定。超时/上下文取消均回可读错误。
// 空 sessionId 前置拦截，不起进程。
func (m *Manager) WaitReady(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("WaitReady 需要 sessionId")
	}
	deadline := time.Now().Add(m.readyBudget)
	for {
		var state string
		if err := m.cli.InvokeInto(ctx, sessionID, jsReadyState, &state); err != nil {
			return fmt.Errorf("读取就绪状态失败: %w", err)
		}
		if state == "ready" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("工程加载超时（仍为 %s）", state)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.pollInterval):
		}
	}
}

// Page 是一张原理图图页（枚举自 getAllSchematicPagesInfo）。Board/Schematic 为后续片
// best-effort 补标（所属板/原理图名），可空。
type Page struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	Board     string `json:"board,omitempty"`
	Schematic string `json:"schematic,omitempty"`
}

// jsListPages 枚举原理图图页（闸二前置）。能列出图页 ≠ 该页已打开，两者粒度不同——
// 真读前还须对目标页 ActivatePage。
const jsListPages = `const ps = await eda.dmt_Schematic.getAllSchematicPagesInfo(); return ps.map(p => ({uuid: p.uuid, name: p.name}))`

// ListPages 列出会话内的原理图图页。空 sessionId 前置拦截不起进程。
func (m *Manager) ListPages(ctx context.Context, sessionID string) ([]Page, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("ListPages 需要 sessionId")
	}
	var pages []Page
	if err := m.cli.InvokeInto(ctx, sessionID, jsListPages, &pages); err != nil {
		return nil, fmt.Errorf("枚举图页失败: %w", err)
	}
	return pages, nil
}

// WaitPages 轮询枚举图页直到非空（水合兜底）。getReadyState=ready 与图页清单填充是两个
// 异步事件——ready 后清单仍可能晚 1~2s 才非空，故单次空枚举不可当作「工程无图页」的
// 终答。命中非空即返回；复用 pollInterval/readyBudget 节奏，预算耗尽仍空才回可读错。
// invoke 错误（非空否问题）立即上抛不空转。
func (m *Manager) WaitPages(ctx context.Context, sessionID string) ([]Page, error) {
	deadline := time.Now().Add(m.readyBudget)
	for {
		pages, err := m.ListPages(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		if len(pages) > 0 {
			return pages, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("该工程没有原理图图页（已等待水合 %v）", m.readyBudget)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(m.pollInterval):
		}
	}
}

// jsOpenDocument 激活指定图页：uuid 走 __CLI__.args 结构化通道读取（非拼进 JS 字面量），
// 从根上免掉注入面。openDocument 同步返回后该页即可读。
const jsOpenDocument = `const a = (typeof __CLI__ !== 'undefined' && __CLI__.args) || {}; return await eda.dmt_EditorControl.openDocument(a.uuid || '')`

// jsWaitDocReady 是文档就绪探针。实测：图页已激活时该 API 永不返回（挂到 CLI 超时才脱手），
// 绝不可当作可靠阻塞调用放进仪式链。
const jsWaitDocReady = `return await eda.dmt_EditorControl.waitForDocumentReady()`

// docReadyBudget 是给 waitForDocumentReady 单独分配的短预算（远小于 invoke 默认 30s）：
// 成功最好，挂起/失败只忽略放行——openDocument 同步返回后即可读，就绪等待本身多余。
const docReadyBudget = 5000

// ActivatePage 走完闸二：先 openDocument 激活目标图页（必需，失败即上抛），再尽力探一次
// waitForDocumentReady——但因其「已完成」态永不返回，只给 5s 短预算，无论成败都放行，
// 不让仪式链吃满外闸。真正的兼底是读取侧对 DOCUMENT_NOT_ACTIVE / stale-session 的重试。
// 空 sessionId / 空 uuid 均前置拦截不起进程。
func (m *Manager) ActivatePage(ctx context.Context, sessionID, pageUUID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("ActivatePage 需要 sessionId")
	}
	if strings.TrimSpace(pageUUID) == "" {
		return fmt.Errorf("ActivatePage 需要图页 uuid")
	}
	args, err := json.Marshal(map[string]string{"uuid": pageUUID})
	if err != nil {
		return fmt.Errorf("序列化图页参数失败: %w", err)
	}
	if _, err := m.cli.InvokeWithArgs(ctx, sessionID, jsOpenDocument, args, edacli.DefaultInvokeTimeoutMS); err != nil {
		return fmt.Errorf("激活图页失败: %w", err)
	}
	// 尽力等就绪，但绝不因它挂起而阻断：短预算 + 失败忽略。
	_ = m.cli.InvokeIntoWithTimeout(ctx, sessionID, jsWaitDocReady, docReadyBudget, nil)
	return nil
}

// NeedPageSelectionError 不是硬失败，而是「选页不确定」的信号：上层工具据此转成反问用户，
// 而不是从候选里瞎猜。Reason：ambiguous（多页且探不到当前页）| duplicate（指定名重名）。
// 文案刻意不含 session/not found/closed 关键词，避免被 isStaleSessionErr 误判触发无谓重试。
type NeedPageSelectionError struct {
	Pages  []Page
	Reason string
	Asked  string
}

func (e *NeedPageSelectionError) Error() string {
	if e.Reason == "duplicate" {
		return fmt.Sprintf("图页名 %q 有多个同名候选，需指定所属板/原理图", e.Asked)
	}
	return fmt.Sprintf("工程有 %d 张图页且无法确定当前页，需用户选择", len(e.Pages))
}

// jsCurrentPage best-effort 探测编辑器当前激活的原理图页（getCurrentSchematicPageInfo 属 BETA，
// 签名未经真机逐字段钉定）——拿不到/报错一律降级，绝不盲信。
const jsCurrentPage = `const p = await eda.dmt_Schematic.getCurrentSchematicPageInfo(); return p ? {uuid: p.uuid, name: p.name} : null`

// jsSchematicsInfo 是「所属原理图/板」标注数据源（BETA，每项带 parentBoardName + 嵌套 page[]）。
const jsSchematicsInfo = `return await eda.dmt_Schematic.getAllSchematicsInfo()`

// probeCurrentPage 返回当前激活图页 uuid；任何不确定都回 ok=false。
func (m *Manager) probeCurrentPage(ctx context.Context, sessionID string) (string, bool) {
	var cur Page
	if err := m.cli.InvokeInto(ctx, sessionID, jsCurrentPage, &cur); err != nil {
		return "", false
	}
	if strings.TrimSpace(cur.UUID) == "" {
		return "", false
	}
	return cur.UUID, true
}

// annotateBoards 尽力给每页补「所属原理图/板」名，让多页反问候选可读；纯只读、失败静默跳过，
// 绝不改变选页结果。
func (m *Manager) annotateBoards(ctx context.Context, sessionID string, pages []Page) {
	var items []struct {
		Name            string `json:"name"`
		ParentBoardName string `json:"parentBoardName"`
		Page            []struct {
			UUID string `json:"uuid"`
		} `json:"page"`
	}
	if err := m.cli.InvokeInto(ctx, sessionID, jsSchematicsInfo, &items); err != nil {
		return
	}
	owner := make(map[string]int, len(pages))
	for i, p := range pages {
		owner[p.UUID] = i
	}
	for _, it := range items {
		for _, pg := range it.Page {
			if i, ok := owner[pg.UUID]; ok && pages[i].Schematic == "" {
				pages[i].Schematic = it.Name
				pages[i].Board = it.ParentBoardName
			}
		}
	}
}

// selectPage 决定读哪张图页：
//   - pageName 非空：精确名匹配；0 命中回「找不到」错（带现有名）、1 命中直选、多命中回 duplicate 反问信号；
//   - pageName 为空：单页直选；多页先探当前激活页命中即选；仍定不下来回 ambiguous 反问信号（绝不硬取 pages[0]）。
func (m *Manager) selectPage(ctx context.Context, sessionID, pageName string, pages []Page) (Page, error) {
	if pageName != "" {
		var matched []Page
		for _, p := range pages {
			if strings.EqualFold(p.Name, pageName) {
				matched = append(matched, p)
			}
		}
		switch len(matched) {
		case 0:
			names := make([]string, 0, len(pages))
			for _, p := range pages {
				names = append(names, p.Name)
			}
			return Page{}, fmt.Errorf("找不到图页 %q（现有: %v）", pageName, names)
		case 1:
			return matched[0], nil
		default:
			return Page{}, &NeedPageSelectionError{Pages: matched, Reason: "duplicate", Asked: pageName}
		}
	}
	if len(pages) == 1 {
		return pages[0], nil
	}
	if cur, ok := m.probeCurrentPage(ctx, sessionID); ok {
		for _, p := range pages {
			if strings.EqualFold(p.UUID, cur) {
				return p, nil
			}
		}
	}
	return Page{}, &NeedPageSelectionError{Pages: pages, Reason: "ambiguous"}
}

// isStaleSessionErr：CLI 对死会话的报错文案未穷举，按保守关键词命中重试。
func isStaleSessionErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "session") || strings.Contains(msg, "not found") || strings.Contains(msg, "closed")
}

// ensureOpenOnce 走单趟完整仪式：ResolveSession → WaitReady → WaitPages → 选页 → ActivatePage。
func (m *Manager) ensureOpenOnce(ctx context.Context, projectPath, pageName string) (string, Page, []Page, error) {
	session, err := m.ResolveSession(ctx, projectPath)
	if err != nil {
		return "", Page{}, nil, err
	}
	if err := m.WaitReady(ctx, session); err != nil {
		return "", Page{}, nil, err
	}
	pages, err := m.WaitPages(ctx, session)
	if err != nil {
		return session, Page{}, nil, err
	}
	m.annotateBoards(ctx, session, pages)
	page, err := m.selectPage(ctx, session, pageName, pages)
	if err != nil {
		return session, Page{}, pages, err
	}
	if err := m.ActivatePage(ctx, session, page.UUID); err != nil {
		return session, page, pages, err
	}
	return session, page, pages, nil
}

// EnsureOpen 是读侧统一入口：确立一个「已打开且激活目标图页」的会话，返回 sessionId 与选中页。
// 对「会话中途失效」重试一次（用户可能在两轮工具调用之间关了工程窗口）。选页不确定时回
// *NeedPageSelectionError（携候选 Pages），由上层转成反问用户，而非瞎猜。
func (m *Manager) EnsureOpen(ctx context.Context, projectPath, pageName string) (string, Page, []Page, error) {
	session, page, pages, err := m.ensureOpenOnce(ctx, projectPath, pageName)
	if err != nil && isStaleSessionErr(err) {
		m.DropSession(session)
		session, page, pages, err = m.ensureOpenOnce(ctx, projectPath, pageName)
	}
	return session, page, pages, err
}

// ===== Source 身份三元组解析（M3 写侧快路径寻址，免图页激活）=====

// Identity 是 Source 快路径的寻址三元组。与 canvas（SCH_Primitive*）路线的本质区别：
// Source 按 {projectId, schematicName, pageName} 身份寻址，不依赖当前激活图页，
// 故读/写可跳过 EnsureOpen 的「图页激活闸」，绕开 waitForDocumentReady 永不返回与多页激活竞态。
type Identity struct {
	ProjectID     string `json:"projectId"`
	SchematicName string `json:"schematicName"`
	PageName      string `json:"pageName"`
}

// identityPollTimeout：原理图枚举水合轮询的 invoke 外闸。真机 ready 早于枚举水合，
// JS 侧最多轮询 15×1s，外闸给足 25s（< edacli.CallTimeout 单次 50s）。
const identityPollTimeout = 25 * time.Second

// jsSourceIdentity 一次 invoke 拿回 projectId + 全部原理图（含图页名与所属板），
// JS 侧轮询到枚举非空再返回（ready 与枚举水合是两个异步事件）。只读，不激活。
const jsSourceIdentity = `const sleep = (ms) => new Promise(r => setTimeout(r, ms));
let schs = [];
for (let i = 0; i < 15; i++) { schs = (await eda.dmt_Schematic.getAllSchematicsInfo()) || []; if (schs.length) break; await sleep(1000); }
const pid = (await eda.dmt_Project.getCurrentProjectInfo()).uuid;
return { projectId: pid, schematics: schs.map(s => ({ name: s.name, board: s.parentBoardName || '', pages: (s.page || []).map(p => p.name) })) };`

type sourceSchematic struct {
	ProjectID  string `json:"projectId"`
	Schematics []struct {
		Name  string   `json:"name"`
		Board string   `json:"board"`
		Pages []string `json:"pages"`
	} `json:"schematics"`
}

// schRef 一个 (原理图, 板, 图页) 候选，供选页与反问标注。
type schRef struct{ sch, board, page string }

// ResolveSourceIdentity 解析 Source 身份三元组（复用 ResolveSession + WaitReady 底座，
// **不做图页激活**）。选页纪律对齐 EnsureOpen 但省去当前页探测（Source 无关激活页）：
// pageName 缺省时仅唯一页才自动选，多页/同名歧义回 *NeedPageSelectionError 让上层反问用户，
// 绝不静默落到第一张。对死会话（中途被关）重试一次。
func (m *Manager) ResolveSourceIdentity(ctx context.Context, projectPath, pageName string) (string, Identity, error) {
	session, id, err := m.resolveSourceIdentityOnce(ctx, projectPath, pageName)
	if err != nil && isStaleSessionErr(err) && !isPageSelectionErr(err) {
		m.DropSession(session)
		session, id, err = m.resolveSourceIdentityOnce(ctx, projectPath, pageName)
	}
	return session, id, err
}

func (m *Manager) resolveSourceIdentityOnce(ctx context.Context, projectPath, pageName string) (string, Identity, error) {
	session, err := m.ResolveSession(ctx, projectPath)
	if err != nil {
		return "", Identity{}, err
	}
	if err := m.WaitReady(ctx, session); err != nil {
		return session, Identity{}, err
	}
	var raw sourceSchematic
	if err := m.cli.InvokeIntoWithTimeout(ctx, session, jsSourceIdentity, int(identityPollTimeout/time.Millisecond), &raw); err != nil {
		return session, Identity{}, fmt.Errorf("解析源身份失败: %w", err)
	}
	if raw.ProjectID == "" || len(raw.Schematics) == 0 {
		return session, Identity{}, fmt.Errorf("工程没有可用的原理图源数据（未加载或为空工程）")
	}
	var all []schRef
	for _, s := range raw.Schematics {
		for _, p := range s.Pages {
			all = append(all, schRef{s.Name, s.Board, p})
		}
	}
	if len(all) == 0 {
		return session, Identity{}, fmt.Errorf("原理图没有图页")
	}
	var pick schRef
	if pageName != "" {
		var matched []schRef
		for _, r := range all {
			if strings.EqualFold(r.page, pageName) {
				matched = append(matched, r)
			}
		}
		switch len(matched) {
		case 0:
			names := make([]string, 0, len(all))
			for _, r := range all {
				names = append(names, r.page)
			}
			return session, Identity{}, fmt.Errorf("找不到图页 %q（现有: %v）", pageName, names)
		case 1:
			pick = matched[0]
		default:
			return session, Identity{}, &NeedPageSelectionError{Pages: refsToPages(matched), Reason: "duplicate", Asked: pageName}
		}
	} else if len(all) == 1 {
		pick = all[0]
	} else {
		return session, Identity{}, &NeedPageSelectionError{Pages: refsToPages(all), Reason: "ambiguous"}
	}
	return session, Identity{ProjectID: raw.ProjectID, SchematicName: pick.sch, PageName: pick.page}, nil
}

// refsToPages 把 Source 选页候选转成 NeedPageSelectionError 的 Page 形态（复用反问输出；
// uuid 对 Source 无意义，留空）。
func refsToPages(rs []schRef) []Page {
	out := make([]Page, 0, len(rs))
	for _, r := range rs {
		out = append(out, Page{Name: r.page, Schematic: r.sch, Board: r.board})
	}
	return out
}

// isPageSelectionErr：选页反问信号不该触发死会话重试（它不是会话失效）。
func isPageSelectionErr(err error) bool {
	var npe *NeedPageSelectionError
	return errors.As(err, &npe)
}

// DropSession 从缓存剔除一个已失效的 sessionId（供后续「会话中途被关」的重试路径复用）。
func (m *Manager) DropSession(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range m.cache {
		if v == sessionID {
			delete(m.cache, k)
		}
	}
}

// normPath 归一化路径用于比对/缓存键：正斜杠 + 小写（Windows 盘符与大小写不敏感匹配，
// 与 CLI 回显的 "D:/project/..." 形态一致）。
func normPath(p string) string {
	p = filepath.ToSlash(p)
	if len(p) >= 2 && p[1] == ':' {
		p = strings.ToLower(p[:2]) + p[2:]
	}
	return strings.ToLower(p)
}
