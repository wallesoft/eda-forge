// Package snapshot 提供 .eprj2/.eprj3 工程文件的快照归档（Save）与完整性校验（Verify）。
// 快照=工程单文件副本，附 SHA-256 校验和；纯标准库、无外部依赖，可离线跑通往返验证。
// 恢复到编辑器（依赖 CLI open）在 restore 侧实现。
package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Info 是一次快照归档的结果。
type Info struct {
	SnapshotPath string    `json:"snapshotPath"` // 快照文件绝对路径
	SourcePath   string    `json:"sourcePath"`   // 源工程绝对路径
	SizeBytes    int64     `json:"sizeBytes"`    // 快照字节数（= 源文件大小）
	SHA256       string    `json:"sha256"`       // 快照内容 SHA-256（十六进制，小写）
	CreatedAt    time.Time `json:"createdAt"`    // 归档时间（同时决定文件名时间戳）
}

// Save 把源工程文件复制到 destDir 作为快照（单文件归档）。
// 目标名 = 原名[_标签][_时间戳].ext，时间戳取秒级 20060102_150405。
// 源必须显式给定（无编辑器会话依赖），扩展名限 .eprj2/.eprj3，回带 SHA-256 供后续 Verify。
func Save(projectPath, destDir, label string) (Info, error) {
	if strings.TrimSpace(projectPath) == "" {
		return Info{}, fmt.Errorf("projectPath 不能为空（快照需显式源工程路径）")
	}
	if strings.TrimSpace(destDir) == "" {
		return Info{}, fmt.Errorf("destDir 不能为空")
	}
	srcAbs, err := filepath.Abs(projectPath)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(srcAbs)
	if err != nil {
		return Info{}, fmt.Errorf("源工程不存在: %w", err)
	}
	if st.IsDir() {
		return Info{}, fmt.Errorf("源工程应是 .eprj2/.eprj3 文件，实际是目录")
	}
	ext := filepath.Ext(srcAbs)
	if ext != ".eprj2" && ext != ".eprj3" {
		return Info{}, fmt.Errorf("期望 .eprj2/.eprj3 文件，实际 %s", ext)
	}
	destAbs, err := filepath.Abs(destDir)
	if err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(destAbs, 0o755); err != nil {
		return Info{}, fmt.Errorf("创建目标目录失败: %w", err)
	}
	// 目标文件名：原名[_标签][_时间戳].ext（标签经 sanitize 防路径分隔符/非法字符）。
	name := strings.TrimSuffix(filepath.Base(srcAbs), ext)
	if label != "" {
		name += "_" + sanitizeFilename(label)
	}
	now := time.Now()
	name += "_" + now.Format("20060102_150405") + ext
	destPath := filepath.Join(destAbs, name)

	sum, size, err := copyFileHashed(srcAbs, destPath)
	if err != nil {
		_ = os.Remove(destPath) // 半截快照不留，避免误当完整归档
		return Info{}, fmt.Errorf("复制失败: %w", err)
	}
	return Info{
		SnapshotPath: destPath,
		SourcePath:   srcAbs,
		SizeBytes:    size,
		SHA256:       sum,
		CreatedAt:    now,
	}, nil
}

// Verify 重算快照文件的 SHA-256 与期望值比对（归档/传输完整性核对）。
// want 为空回参数错；文件不可读回错；不匹配回 (false, nil)。
func Verify(snapshotPath, want string) (bool, error) {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return false, fmt.Errorf("want 校验和不能为空")
	}
	abs, err := filepath.Abs(snapshotPath)
	if err != nil {
		return false, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return false, fmt.Errorf("快照文件不可读: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

// copyFileHashed 边复制边算 SHA-256（单次流式，免二次读文件），回十六进制校验和与字节数。
func copyFileHashed(src, dst string) (string, int64, error) {
	sf, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer sf.Close()
	df, err := os.Create(dst)
	if err != nil {
		return "", 0, err
	}
	defer df.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(df, h), sf)
	if err != nil {
		return "", 0, err
	}
	if err := df.Sync(); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// sanitizeFilename 把标签压成文件名安全片段：保留字母数字、-、_ 及非 ASCII（中文）字节，
// 其余（含路径分隔符、空格）替换为下划线，防标签污染快照文件名或穿越路径。
func sanitizeFilename(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80 {
			out = append(out, c)
		} else {
			out = append(out, '_')
		}
	}
	return string(out)
}
