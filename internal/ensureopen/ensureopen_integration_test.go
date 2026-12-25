package ensureopen

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wallesoft/eda-forge/internal/edacli"
	"github.com/wallesoft/eda-forge/internal/reserve"
	"github.com/wallesoft/eda-forge/internal/stock"
)

// fullFake 是一台覆盖完整仪式链调用序列的假 CLI：session list / open / invoke（按 --code
// 分派 getReadyState / getAllSchematicPagesInfo / getAllSchematicsInfo / getCurrentSchematicPageInfo
// / openDocument / waitForDocumentReady）。务必喂一条 origin=user 的存活会话，否则 ResolveSession
// 空路径分支会在底座处直接失败（假桩漏喂前置闸 = 伪功能缺陷）。
type fullFake struct {
	sessions   string
	readySeq   []string // getReadyState 依序应答；"ERR:" 前缀 = 回 EXECUTION_ERROR
	pages      string   // getAllSchematicPagesInfo 的 value JSON
	schematics string   // getAllSchematicsInfo 的 value JSON；""=回错，令 annotateBoards 静默跳过
	current    string   // getCurrentSchematicPageInfo 的 value；""=回 null（探不到当前页）
	bom        string   // getNetlist（BOM 提取）返回的已聚合 BOM value；""=空清单
	openOK     bool
	waitOK     bool
	calls      [][]string
	readyN     int
}

func (f *fullFake) run(_ context.Context, exe string, args ...string) (string, string, error) {
	f.calls = append(f.calls, append([]string{exe}, args...))
	if len(args) == 0 {
		return "", "", errors.New("no args")
	}
	switch args[0] {
	case "session":
		return `{"ok":true,"value":` + f.sessions + `}`, "", nil
	case "open":
		return `{"ok":true,"value":{"sessionId":"NEW"}}`, "", nil
	case "invoke":
		code := argVal(args, "--code")
		switch {
		case strings.Contains(code, "getNetlist"):
			if f.bom == "" {
				return `{"ok":true,"value":{"items":[],"itemCount":0,"codedCount":0}}`, "", nil
			}
			return `{"ok":true,"value":` + f.bom + `}`, "", nil
		case strings.Contains(code, "getReadyState"):
			s := f.readySeq[len(f.readySeq)-1]
			if f.readyN < len(f.readySeq) {
				s = f.readySeq[f.readyN]
			}
			f.readyN++
			if strings.HasPrefix(s, "ERR:") {
				return "EXECUTION_ERROR: " + strings.TrimPrefix(s, "ERR:"), "", nil
			}
			return `{"ok":true,"value":"` + s + `"}`, "", nil
		case strings.Contains(code, "getAllSchematicPagesInfo"):
			return `{"ok":true,"value":` + f.pages + `}`, "", nil
		case strings.Contains(code, "getAllSchematicsInfo"):
			if f.schematics == "" {
				return "EXECUTION_ERROR: beta api unavailable", "", nil
			}
			return `{"ok":true,"value":` + f.schematics + `}`, "", nil
		case strings.Contains(code, "getCurrentSchematicPageInfo"):
			v := f.current
			if v == "" {
				v = "null"
			}
			return `{"ok":true,"value":` + v + `}`, "", nil
		case strings.Contains(code, "openDocument"):
			if f.openOK {
				return `{"ok":true,"value":"doc"}`, "", nil
			}
			return "EXECUTION_ERROR: DOCUMENT_NOT_ACTIVE", "", nil
		case strings.Contains(code, "waitForDocumentReady"):
			if f.waitOK {
				return `{"ok":true,"value":true}`, "", nil
			}
			return "EXECUTION_ERROR: timeout", "", nil
		}
	}
	return "", "", errors.New("unexpected: " + strings.Join(args, " "))
}

const userSessions = `[{"sessionId":"U1","status":"alive","origin":"user","path":null}]`

func TestEnsureOpenHappySinglePage(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	session, page, pages, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("单页仪式链应贯通: %v", err)
	}
	if session != "U1" || page.UUID != "u1@h" || len(pages) != 1 {
		t.Errorf("session=%q page=%+v pages=%d", session, page, len(pages))
	}
	// 时序：就绪 → 枚举 → 激活。
	iReady := indexOfCmdContains(f.calls, "getReadyState")
	iPages := indexOfCmdContains(f.calls, "getAllSchematicPagesInfo")
	iOpen := indexOfCmdContains(f.calls, "openDocument")
	if !(iReady >= 0 && iReady < iPages && iPages < iOpen) {
		t.Errorf("调用时序应为 ready→pages→open，got ready=%d pages=%d open=%d", iReady, iPages, iOpen)
	}
}

func TestEnsureOpenReusesUserSessionNoOpen(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	if _, _, _, err := m.EnsureOpen(context.Background(), "", ""); err != nil {
		t.Fatal(err)
	}
	if hasCmd(f.calls, "open") {
		t.Errorf("空路径复用用户 GUI 会话，不应 open")
	}
}

func TestEnsureOpenSelectByName(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, page, _, err := m.EnsureOpen(context.Background(), "", "P2")
	if err != nil {
		t.Fatalf("按名应命中: %v", err)
	}
	if page.UUID != "u2@h" {
		t.Errorf("page=%+v want u2@h", page)
	}
	// openDocument 应把选中的 uuid 经 --args 传入。
	iOpen := indexOfCmdContains(f.calls, "openDocument")
	if iOpen < 0 || !strings.Contains(argVal(f.calls[iOpen], "--args"), "u2@h") {
		t.Errorf("openDocument --args 应含选中 uuid: %+v", f.calls[iOpen])
	}
}

func TestEnsureOpenByNameNotFound(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, _, pages, err := m.EnsureOpen(context.Background(), "", "nope")
	if err == nil || !strings.Contains(err.Error(), "找不到图页") {
		t.Fatalf("指定名无命中应报错: %v", err)
	}
	if len(pages) != 2 {
		t.Errorf("应回候选清单，pages=%d", len(pages))
	}
	if indexOfCmdContains(f.calls, "openDocument") >= 0 {
		t.Errorf("选页未定不应激活")
	}
}

func TestEnsureOpenAmbiguousMultiPage(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		current:  "", // 探不到当前页
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, _, _, err := m.EnsureOpen(context.Background(), "", "")
	var sel *NeedPageSelectionError
	if !errors.As(err, &sel) {
		t.Fatalf("多页定不下来应回反问信号: %v", err)
	}
	if sel.Reason != "ambiguous" || len(sel.Pages) != 2 {
		t.Errorf("sel=%+v", sel)
	}
	if strings.Contains(strings.ToLower(err.Error()), "session") {
		t.Errorf("反问文案不应含 session 关键词（会误触重试）: %v", err)
	}
}

func TestEnsureOpenDuplicateByName(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P"},{"uuid":"u2@h","name":"P"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, _, _, err := m.EnsureOpen(context.Background(), "", "P")
	var sel *NeedPageSelectionError
	if !errors.As(err, &sel) {
		t.Fatalf("重名应回反问信号: %v", err)
	}
	if sel.Reason != "duplicate" || sel.Asked != "P" || len(sel.Pages) != 2 {
		t.Errorf("sel=%+v", sel)
	}
}

func TestEnsureOpenProbeCurrentDefault(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"},{"uuid":"u2@h","name":"P2"}]`,
		current:  `{"uuid":"u2@h","name":"P2"}`, // 当前激活页 = u2
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	_, page, _, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("应选当前激活页: %v", err)
	}
	if page.UUID != "u2@h" {
		t.Errorf("page=%+v want u2@h", page)
	}
}

func TestEnsureOpenStaleSessionRetry(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ERR:SESSION_NOT_FOUND", "ready"}, // 首趟撞死会话，二趟就绪
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: true,
	}
	m := New(edacli.NewClient("x", f.run))
	session, page, _, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("死会话应重试一次后成功: %v", err)
	}
	if session != "U1" || page.UUID != "u1@h" {
		t.Errorf("session=%q page=%+v", session, page)
	}
	if f.readyN < 2 {
		t.Errorf("应至少轮询两轮（首失败→重试）readyN=%d", f.readyN)
	}
}

func TestEnsureOpenWaitDegradeStillOk(t *testing.T) {
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		openOK:   true, waitOK: false, // waitForDocumentReady 挂起/失败
	}
	m := New(edacli.NewClient("x", f.run))
	_, page, _, err := m.EnsureOpen(context.Background(), "", "")
	if err != nil {
		t.Fatalf("wait 挂起应降级放行: %v", err)
	}
	if page.UUID != "u1@h" {
		t.Errorf("page=%+v", page)
	}
	if indexOfCmdContains(f.calls, "waitForDocumentReady") < 0 {
		t.Errorf("激活后应探一次 waitForDocumentReady")
	}
}

// TestFullPipelineEnsureOpenToReserve 是 M6 的竖切全链旗舰测：一台假 CLI 同时喂
// ensureOpen 完整仪式序列（session→ready→pages→activate）与 getNetlist（BOM 提取），
// 串起「打开图纸 → 提取 BOM → 一键落库存预约」的跨包接线，验证被复用底座的
// 调用序列一路贯通（假桩须补齐底座前置闸，勿只喂末端方法名）。
func TestFullPipelineEnsureOpenToReserve(t *testing.T) {
	ctx := context.Background()
	const bomJSON = `{"items":[{"ccode":"C1","designators":["R1","R2"],"value":"10K","fp":"0402","qty":2},{"ccode":"C2","designators":["C3","C4","C5"],"value":"100nF","fp":"0402","qty":3},{"ccode":"","designators":["D1"],"value":"LED","fp":"","qty":1}],"itemCount":3,"codedCount":2,"truncated":false}`
	f := &fullFake{
		sessions: userSessions,
		readySeq: []string{"ready"},
		pages:    `[{"uuid":"u1@h","name":"P1"}]`,
		bom:      bomJSON,
		openOK:   true, waitOK: true,
	}
	client := edacli.NewClient("x", f.run)
	m := New(client)
	session, page, _, err := m.EnsureOpen(ctx, "", "")
	if err != nil {
		t.Fatalf("底座仪式链应贯通: %v", err)
	}
	// BOM 提取复用同一台假 CLI（getNetlist 分支）。
	bom, err := client.Bom(ctx, session)
	if err != nil {
		t.Fatalf("BOM 提取应成功: %v", err)
	}
	if bom.ItemCount != 3 || bom.CodedCount != 2 {
		t.Fatalf("bom itemCount=%d codedCount=%d", bom.ItemCount, bom.CodedCount)
	}
	// 库存参照：C1 充足、C2 缺 1、LED 未建档。
	store := stock.NewMemStore()
	for _, p := range []stock.Part{{Ccode: "C1", Stock: 5}, {Ccode: "C2", Stock: 2}} {
		if err := store.UpsertPart(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	res, err := reserve.NewMachine(store).Reserve(ctx, bom, page.UUID, 7)
	if err != nil {
		t.Fatalf("一键 reserve 应成功: %v", err)
	}
	if res.Report.TotalDemand != 6 || res.Report.TotalOnHand != 4 || res.Report.TotalPurchase != 2 {
		t.Errorf("分诊合计 demand=%d onHand=%d purchase=%d, want 6/4/2",
			res.Report.TotalDemand, res.Report.TotalOnHand, res.Report.TotalPurchase)
	}
	if res.Report.FullyCovered() {
		t.Errorf("C2 缺货 + LED 未建档，不应全覆盖")
	}
	if len(res.FrozenIDs) != 2 {
		t.Errorf("应冻结 2 条 existing 预约, got=%d", len(res.FrozenIDs))
	}
	// 冻结只增 frozen，不动 stock。
	c1, ok, err := store.GetPart(ctx, "C1")
	if !ok || err != nil || c1.Stock != 5 || c1.Frozen != 2 {
		t.Errorf("C1 应 stock=5 frozen=2, got %+v", c1)
	}
	// 预约按激活页归组。
	list, err := store.ListReservations(ctx, page.UUID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("按图 %q 应 2 条预约, got=%d", page.UUID, len(list))
	}
	for _, r := range list {
		if r.State != stock.ResReserved {
			t.Errorf("预约应 reserved, got %s", r.State)
		}
	}
	// 时序：激活之后才提 BOM。
	if indexOfCmdContains(f.calls, "getNetlist") < indexOfCmdContains(f.calls, "openDocument") {
		t.Errorf("getNetlist 应在 openDocument 激活之后")
	}
}
