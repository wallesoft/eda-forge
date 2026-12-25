package snapshot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// RestoreInfo 是一次恢复的结果。
type RestoreInfo struct {
	SessionID   string `json:"sessionId"`   // 编辑器新打开的会话 id（内容仍在异步加载，读前需 ensureOpen 仪式）
	ProjectPath string `json:"projectPath"` // 被打开的快照绝对路径
}

// Restore 用官方 CLI `open --path` 把快照文件在编辑器中打开，返回新会话 id。
// 与 Save 对称构成快照生命周期：Save 归档 → （Verify 核对）→ Restore 恢复。
// 纯前置校验（空参 / 不存在 / 目录 / 非 .eprj2·.eprj3）不起任何进程；真正打开经
// 传入的 edacli.Client（可注入假 Runner，脱真 EDA 亦可测命令构造与 sessionId 解析）。
func Restore(ctx context.Context, cli *edacli.Client, snapshotPath string) (RestoreInfo, error) {
	if cli == nil {
		return RestoreInfo{}, fmt.Errorf("需要 edacli 客户端")
	}
	if strings.TrimSpace(snapshotPath) == "" {
		return RestoreInfo{}, fmt.Errorf("snapshotPath 不能为空")
	}
	abs, err := filepath.Abs(snapshotPath)
	if err != nil {
		return RestoreInfo{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return RestoreInfo{}, fmt.Errorf("快照文件不存在: %w", err)
	}
	if st.IsDir() {
		return RestoreInfo{}, fmt.Errorf("快照应是 .eprj2/.eprj3 文件，实际是目录")
	}
	if ext := filepath.Ext(abs); ext != ".eprj2" && ext != ".eprj3" {
		return RestoreInfo{}, fmt.Errorf("期望 .eprj2/.eprj3 快照文件，实际 %s", ext)
	}
	// Open 内部对路径做 ToSlash（Windows 反斜杠 → 正斜杠），此处传本地绝对路径即可。
	sid, err := cli.Open(ctx, abs)
	if err != nil {
		return RestoreInfo{}, fmt.Errorf("恢复打开失败: %w", err)
	}
	return RestoreInfo{SessionID: sid, ProjectPath: abs}, nil
}
