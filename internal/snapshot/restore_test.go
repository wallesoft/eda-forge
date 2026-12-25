package snapshot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
)

// openFake 假 Runner：应答 edacli `open --path`，捕获入参供命令构造断言。
type openFake struct {
	value    string // open 回的 value JSON（含 sessionId）
	errLine  string // 非空 = 直接回进程错误（模拟信封失败）
	calls    [][]string
	captureP bool // 是否捕获（测前置拦截零进程时用计数即可，这里保留全量）
}

func (f *openFake) run(_ context.Context, _ string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{}, args...))
	if f.errLine != "" {
		return "", f.errLine, nil
	}
	return `{"ok":true,"value":` + f.value + `}`, "", nil
}

func argAt(args []string, flag string) string {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func mkSnapshot(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "demo.eprj2")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRestoreHappyOpensByPath(t *testing.T) {
	snap := mkSnapshot(t)
	abs, _ := filepath.Abs(snap)
	f := &openFake{value: `{"sessionId":"S9"}`}
	info, err := Restore(context.Background(), edacli.NewClient("x", f.run), snap)
	if err != nil {
		t.Fatalf("err=%v want nil", err)
	}
	if info.SessionID != "S9" {
		t.Errorf("SessionID=%q want S9", info.SessionID)
	}
	if info.ProjectPath != abs {
		t.Errorf("ProjectPath=%q want %q", info.ProjectPath, abs)
	}
	// 断言 CLI 命令构造：open --path <ToSlash 绝对路径>。
	if len(f.calls) != 1 {
		t.Fatalf("应恰好起一次进程，calls=%d", len(f.calls))
	}
	got := f.calls[0]
	if len(got) == 0 || got[0] != "open" {
		t.Fatalf("首参应为 open，得 %v", got)
	}
	if want := filepath.ToSlash(abs); argAt(got, "--path") != want {
		t.Errorf("--path=%q want %q", argAt(got, "--path"), want)
	}
}

func TestRestoreGuardsNoProcess(t *testing.T) {
	// 各非法入参：空路径 / 不存在 / 目录 / 错扩展 / nil 客户端，均前置拦截、零进程。
	snap := mkSnapshot(t)
	dir := t.TempDir()
	wrongExt := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(wrongExt, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
		want string
	}{
		{"empty", "", "snapshotPath 不能为空"},
		{"missing", filepath.Join(dir, "nope.eprj2"), "快照文件不存在"},
		{"dir", dir, "实际是目录"},
		{"wrongExt", wrongExt, "期望 .eprj2/.eprj3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &openFake{value: `{"sessionId":"S"}`}
			_, err := Restore(context.Background(), edacli.NewClient("x", f.run), tc.path)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v 应含「%s」", err, tc.want)
			}
			if len(f.calls) != 0 {
				t.Errorf("非法入参不应起进程，calls=%d", len(f.calls))
			}
		})
	}

	// nil 客户端。
	if _, err := Restore(context.Background(), nil, snap); err == nil ||
		!strings.Contains(err.Error(), "需要 edacli 客户端") {
		t.Fatalf("nil 客户端 err=%v", err)
	}
}

func TestRestoreOpenFailurePropagates(t *testing.T) {
	snap := mkSnapshot(t)
	// open 回进程错误 → Restore 包一层「恢复打开失败」。
	f := &openFake{errLine: "connection refused"}
	_, err := Restore(context.Background(), edacli.NewClient("x", f.run), snap)
	if err == nil || !strings.Contains(err.Error(), "恢复打开失败") {
		t.Fatalf("err=%v 应含「恢复打开失败」", err)
	}
	// open 成功但无 sessionId → edacli.Open 报错，同样被包裹。
	f2 := &openFake{value: `{}`}
	_, err = Restore(context.Background(), edacli.NewClient("x", f2.run), snap)
	if err == nil || !strings.Contains(err.Error(), "恢复打开失败") {
		t.Fatalf("无 sessionId err=%v 应含「恢复打开失败」", err)
	}
}
