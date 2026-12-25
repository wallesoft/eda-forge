package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mkProject 在临时目录造一个 .eprj2 源文件并回其路径。
func mkProject(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("写源文件失败: %v", err)
	}
	return p
}

func TestSaveAndVerifyRoundtrip(t *testing.T) {
	src := t.TempDir()
	content := `{"uuid":"P1","sheets":[1,2,3]}`
	project := mkProject(t, src, "demo.eprj2", content)
	dest := filepath.Join(src, "snaps")

	info, err := Save(project, dest, "before-refactor")
	if err != nil {
		t.Fatalf("Save err=%v", err)
	}

	// 快照落在 dest 下、扩展名保留。
	if filepath.Dir(info.SnapshotPath) != func() string { a, _ := filepath.Abs(dest); return a }() {
		t.Errorf("快照目录=%q want %s", filepath.Dir(info.SnapshotPath), dest)
	}
	if filepath.Ext(info.SnapshotPath) != ".eprj2" {
		t.Errorf("扩展名=%q want .eprj2", filepath.Ext(info.SnapshotPath))
	}
	// 文件名含原名主干 + 标签。
	base := filepath.Base(info.SnapshotPath)
	if !strings.HasPrefix(base, "demo_before-refactor_") {
		t.Errorf("文件名=%q 应以 demo_before-refactor_ 开头", base)
	}

	// SHA-256 与内容独立算的一致；SizeBytes 对齐。
	sum := sha256.Sum256([]byte(content))
	if want := hex.EncodeToString(sum[:]); info.SHA256 != want {
		t.Errorf("SHA256=%q want %q", info.SHA256, want)
	}
	if info.SizeBytes != int64(len(content)) {
		t.Errorf("SizeBytes=%d want %d", info.SizeBytes, len(content))
	}
	// 快照字节与源一致。
	got, err := os.ReadFile(info.SnapshotPath)
	if err != nil || string(got) != content {
		t.Errorf("快照内容不一致: err=%v got=%q", err, got)
	}
	// Verify 通过。
	ok, err := Verify(info.SnapshotPath, info.SHA256)
	if err != nil || !ok {
		t.Errorf("Verify=%v err=%v want true", ok, err)
	}
}

func TestSaveRejectsWrongExt(t *testing.T) {
	src := t.TempDir()
	project := mkProject(t, src, "notes.txt", "x")
	_, err := Save(project, t.TempDir(), "")
	if err == nil || !strings.Contains(err.Error(), "期望 .eprj2/.eprj3") {
		t.Fatalf("err=%v 应含「期望 .eprj2/.eprj3」", err)
	}
}

func TestSaveRejectsDir(t *testing.T) {
	src := t.TempDir()
	dirProject := filepath.Join(src, "fake.eprj2")
	if err := os.Mkdir(dirProject, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(dirProject, t.TempDir(), ""); err == nil ||
		!strings.Contains(err.Error(), "实际是目录") {
		t.Fatalf("err=%v 应拒目录源", err)
	}
}

func TestSaveMissingSource(t *testing.T) {
	_, err := Save(filepath.Join(t.TempDir(), "nope.eprj2"), t.TempDir(), "")
	if err == nil || !strings.Contains(err.Error(), "源工程不存在") {
		t.Fatalf("err=%v 应含「源工程不存在」", err)
	}
}

func TestSaveEmptyArgs(t *testing.T) {
	if _, err := Save("", "d", ""); err == nil || !strings.Contains(err.Error(), "projectPath 不能为空") {
		t.Fatalf("空 projectPath err=%v", err)
	}
	if _, err := Save("a.eprj2", "", ""); err == nil || !strings.Contains(err.Error(), "destDir 不能为空") {
		t.Fatalf("空 destDir err=%v", err)
	}
}

func TestVerifyTampered(t *testing.T) {
	src := t.TempDir()
	project := mkProject(t, src, "demo.eprj2", "original")
	info, err := Save(project, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	// 篡改快照内容 → Verify 应检出 false。
	if err := os.WriteFile(info.SnapshotPath, []byte("tampered!!"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err := Verify(info.SnapshotPath, info.SHA256)
	if err != nil {
		t.Fatalf("Verify err=%v", err)
	}
	if ok {
		t.Error("篡改后 Verify 应回 false")
	}
}

func TestVerifyEmptyWant(t *testing.T) {
	src := t.TempDir()
	project := mkProject(t, src, "demo.eprj2", "x")
	info, err := Save(project, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(info.SnapshotPath, "  "); err == nil ||
		!strings.Contains(err.Error(), "校验和不能为空") {
		t.Fatalf("空 want err=%v", err)
	}
}

// 标签含路径分隔符/穿越序列时须被净化，绝不落到 dest 之外或改写路径。
func TestSaveLabelSanitizedNoTraversal(t *testing.T) {
	src := t.TempDir()
	project := mkProject(t, src, "demo.eprj2", "x")
	dest := filepath.Join(src, "out")

	info, err := Save(project, dest, "../../evil path")
	if err != nil {
		t.Fatalf("Save err=%v", err)
	}
	// 快照必须仍在 dest 目录内。
	if filepath.Dir(info.SnapshotPath) != func() string { a, _ := filepath.Abs(dest); return a }() {
		t.Errorf("快照逃逸出 dest: %q", info.SnapshotPath)
	}
	base := filepath.Base(info.SnapshotPath)
	if strings.ContainsAny(base, `/\ `) {
		t.Errorf("净化后文件名仍含分隔符/空格: %q", base)
	}
}
