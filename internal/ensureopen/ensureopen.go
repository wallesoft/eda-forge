// Package ensureopen 承载 EDA 读/写侧的「仪式底座」：在真正调用 eda.* 之前，
// 先把一个可复用的会话确立到「已打开且可读」的状态。官方 CLI 的会话与加载有两道
// 强制闸——open 返回 sessionId 只代表窗口建立（内容异步加载）、图页未激活时读取直接
// 报 DOCUMENT_NOT_ACTIVE——跳过任一道都会静默拿到空结果。本包把这套时序收敛成一个入口。
//
// M2 仪式底座逐步落地：resolveSession 会话复用/新建（片1）· WaitReady 工程就绪轮询（片2）；
// 图页激活与端到端集成在后续片补齐。
package ensureopen

import (
	"context"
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
