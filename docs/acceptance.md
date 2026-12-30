# 目标验收表

> 本文对标赛事交付硬要求：**目标验收表 + ≥3 个可运行测试案例**。
> 所有「已实现」项均以本公开仓内的真实代码与 `go test` 用例为证据，评审 clone 后无需真 EDA、无需任何外部服务即可复现。
> 复现步骤见 [`README.md` § 复现指南](../README.md)。

**状态图例**
- ✅ 公开仓已实现且测通
- 🔧 已实现，但为仓内 **mini 库存参照**（与完整业务后端的差异已在备注列写明）
- ⏳ 路线图，尚未移植（见 `CHANGELOG.md`）
- 🔬 实验性 / 加分项，不承诺 GA

---

## 1. 验收表（能力 × 验收标准 × 证据 × 状态）

| # | 目标能力 | 验收标准（可观测） | 证据 / 测试 | 状态 |
|---|---|---|---|---|
| V1 | 官方 CLI 连接 | `doctor` 返已连接结论；未开 EDA 时优雅降级文案，不硬崩 | `TestDoctorConnected` / `TestDoctorNotConnected` / `TestDoctorProcessFailure` | ✅ |
| V2 | exe 自动定位 | 环境变量 → 已知安装目录 → PATH 三级探测 `lceda-pro`/`easyeda-pro`，含版本下限闸 | `TestLocateEnv` / `TestLocateEnvInvalidFallsBack` / `TestDetectLowVersion` | ✅ |
| V3 | ensureOpen 仪式 | open → 轮询 ready → 枚举图页 → 激活；`waitForDocumentReady` 在已激活页永不返回时走**独立短超时降级放行**（不挂死） | `TestEnsureOpenHappySinglePage` / `TestActivatePageWaitHangsDegrades` / `TestEnsureOpenWaitDegradeStillOk` | ✅ |
| V4 | 工程快照 | `snapshot` 单次读齐就绪态 + 工程信息 + 原理图/图页清单，体量小 | `TestSnapshotParses` / `TestSnapshotEmptyProject`；真机已验（副本会话实测就绪 `ready` / 工程 / 1 原理图 1 图页） | ✅ 真机已验（顺带修正真机暴露的 JS 分组括号错位） |
| V5 | 原理图摘要（token 收口） | 摘要在 EDA 进程内裁剪，Go 侧再套防御性收敛；占用随模块数而非器件数增长，超预算置 `Truncated` | `TestEnforceBudgetComps` / `TestEnforceBudgetNets` | ✅ |
| V6 | 网表下钻 | `netlist` 按 net / designator 返切片，一次答一点；键升序保证可复现 | `TestNetlistByNet` / `TestNetlistByDesignator` / `TestNetListSorted` | ✅ |
| V7 | BOM 提取 | `bom.extract` 返位号 / C 码 / 值 / 封装 / 数量，同 C 码聚合、未编码退位号各成一行 | `TestBomParses` / `TestBomSortDesignators` / `TestBomEnforceBudget` | ✅ |
| V8 | 一键预约分诊 | 抽 BOM → 命中库存=existing、查无此料/不足=purchase；同码大小写不敏感去重合并 | `TestTriageAllExisting` / `TestTriagePurchaseWhenNoStock` / `TestTriagePartialSplitNoOversell` / `TestTriageDedupAggregationCaseInsensitive` | ✅ |
| V9 | 冻结防超卖 | 可用不足即整单**原子回滚**；冻结后 可用=Stock−Frozen 降、总库存不变 | `TestFreezeAndGuards` / `TestFreezeReportAllOrNothing` / `TestFreezeRollbackOnAddFailure` | ✅ |
| V10 | 实扣（Commit） | reserved→committed 时 Stock 与 Frozen **成对**降、可用不变；非法/重复迁移幂等不二次抖库存 | `TestCommitReleaseReverseAccounting` / `TestIllegalAndDoubleTransition` / `TestCommitRollbackOnSetFailure` | 🔧 mini 参照按总量记账；完整版按存储格 FIFO 扣减、归零置 EMPTY、写出库流水、三账一致 —— 属仓外业务后端，未纳入参照 |
| V11 | 红冲回退（Reverse） | committed→reversed 时把出库量补回总库存，走完一圈精确还原、账平 | `TestCommitReleaseReverseAccounting` | 🔧 同上；完整版的格子回填 / 入库流水未纳入参照 |
| V12 | re-extract 幂等 | 同图重抽不双记账（改量收敛、删料归还、不动手工/已实扣行） | — | ⏳ 路线图未移植 |
| V13 | 未归组迁移 | 图从未归组归入正式项目，只重挂归属、冻结总量不变 | — | ⏳ 路线图未移植 |
| V14 | 工程快照 / 恢复 | `.eprj3`/`.eprj2` 快照落盘（附 SHA-256 完整性校验）→ CLI `open --path` 恢复到编辑器 | `internal/snapshot` `Save`/`Verify`/`Restore`（`TestSaveAndVerifyRoundtrip` / `TestVerifyTampered` / `TestRestoreHappyOpensByPath` 等 11 测）；CLI `archive save/verify/restore` 已接命令面（`cmd/edaforge`），save/verify 脱 EDA 端到端实证 | ✅ 副本真机往返达成（save→verify→发散→restore→回读，快照归档态与已发散副本可区分） |
| V15 | 跨平台测试可跑 | CI 在 Linux + Windows `go build/vet/test` 全绿（脱真 EDA，走假桩） | `.github/workflows/ci.yml`（矩阵，Linux 带 `-race`）+ `.gitattributes`（`eol=lf`） | ✅ |
| V16 | ≥3 可运行案例 | 本文 §2 四个案例在公开仓 `go test` 一键复现 | 见 §2 | ✅ |
| V17 | 脱敏达标 | clone 后不访问任何私有服务即 `build + test` 全绿；仓内无 config / db / key / 私有路径泄漏 | 见 §3 自查 | ✅ |
| V18 | 库存→EDA 外部库（加分） | 库存以活库注入器件面板、属性随件带出、重跑零重注册 | — | 🔬 未做 |
| V19 | 自然语言改板 / 自动布局（加分） | 可选展示，标实验、需人确认、BETA 降级 | — | 🔬 未做 |

---

## 2. 可运行测试案例（≥3，评审照此复现）

> 设计原则：全部在**假 CLI 桩 + 仓内 mini 库存参照**下跑通，无需真 EDA、无需外部数据库。命令以 Git Bash 为准。

### TC1 · 连接与读图仪式
```bash
go test ./internal/ensureopen -run TestEnsureOpen -v
go test ./internal/ensureopen -run TestActivatePageWaitHangsDegrades -v
```
**预期**：正常仪式链贯通；模拟「已激活页 docReady 永不返回」时在短超时内降级放行、不挂死。
**对应**：V1 / V3 / V4。

### TC2 · 摘要与下钻不炸 token
```bash
go test ./internal/edacli -run 'EnforceBudget|Netlist|Bom' -v
```
**预期**：大网表夹具经进程内裁剪 + Go 侧二次收敛，输出落在预算内且 `Truncated` 标记正确；下钻按键升序。
**对应**：V5 / V6 / V7。

### TC3 · BOM → 库存预约闭环（差异化头牌）
```bash
go test ./internal/reserve -run 'TestTriage|TestFreeze|TestCommitRelease|TestReserveEndToEnd' -v
```
**预期**：分诊 existing/purchase（同码去重、不足转购）→ 冻结防超卖与原子回滚 → Commit/Reverse 成对记账并沿全圈还原、无孤儿占用；端到端拆分（部分可用行拆 existing+purchase、无码整行入购）。
**对应**：V8 / V9 / V10 / V11。

### TC4 · 竖切全链：打开图纸 → 提取 BOM → 一键预约
```bash
go test ./internal/ensureopen -run TestFullPipelineEnsureOpenToReserve -v
```
**预期**：一台假 CLI 同时喂 ensureOpen 完整仪式序列与 BOM 提取，串起跨包接线；断言分诊合计（需求/可占/需购 = 6/4/2）、冻结只增 Frozen 不动 Stock、预约按激活图页归组且状态 reserved、`getNetlist` 晚于 `openDocument` 的时序。
**对应**：V3 + V7 + V8 + V9 端到端。

### TC5 · 工程快照归档→校验→恢复（离线可复现）
```bash
go test ./internal/snapshot -v
```
**预期**：`t.TempDir` 造 `.eprj2` 源→`Save` 单文件归档（名 `原名_标签_时间戳.ext`）并回 SHA-256；`Verify` 重算比对通过、篡改后检出 false；`Restore` 经注入的假 Runner 断言 `open --path <ToSlash 绝对路径>` 恰好一次并回 sessionId。错扩展/目录/缺失/空参/nil 客户端均前置拦截零进程；标签含路径分隔符被净化不越界。
**对应**：V14（快照归档 + 恢复代码 + CLI `archive` 命令面）。

> 一键跑全部（五包 136 顶层用例，含子测试 145 项）：`go test ./...`。

---

## 3. 脱敏自查（V17）

- 仓内不含任何私有服务地址、凭据、数据库连接串；配置仅随包 `*.example`，真实值一律不入库（见 `.gitignore`）。不引用任何外部开发仓的名称与路径。
- 库存侧为**仓内精简参照**（`internal/stock`），基于标准库 `database/sql`，不绑定任何具体驱动与私有系统；可整体替换为真实后端。
- 自检命令（应无命中）。注意：字面串如 “db” 会合法命中 `sql.DB`，故只扫真正的凭据/私钥/私有路径；并用字符类打断字面量防 grep 命中本行自身：
  ```bash
  grep -rniE "BEGIN RS[A] PRIVATE|BEGIN OPENSS[H] PRIVATE|/home/[a-z]|[Uu]s[e]rs[\\]|p[a]ssword=|se[c]ret=|a[p]i[_-]?[k]ey=" . --include='*.go' --include='*.md'
  ```
  预期：无任何输出（退出码 1）。

---

## 4. 与赛事评审硬要求对照

| 赛事要求 | 落点 | 状态 |
|---|---|---|
| 实质接入官方 CLI / `.eprj` | 全程走官方 CLI exec-per-call（`internal/edacli`）；真机接入实证见 [`topic-alignment.md`](topic-alignment.md) | ✅ 读侧 + 写侧 batch-modify（source 同源回读 `verified` + 二次 `--dry-run` 复核 `SAME`）+ archive 副本往返均本机 lceda-pro 4.1.105 真机达成 |
| GitHub 公开仓 + 真实连续开发记录 | `wallesoft/eda-forge`，按里程碑小步提交（见 git log / `CHANGELOG.md`）——2026-12-21 起 37 个连续提交 | ✅ |
| 中文 README | [`README.md`](../README.md) 含复现指南 | ✅ |
| 目标验收表 | 本文 §1 | ✅ |
| ≥3 可运行测试案例 | 本文 §2（TC1–TC5）+ `scripts/demo.sh` 一键全链路 | ✅ |
| 安装步骤 / 运行命令 / 预期结果 | `README.md` § 复现指南（逐命令预期输出 + 退出码约定） | ✅ |
| 必带参赛话题 #嘉立创EDA AI生态热身赛 | `README.md` 首尾两处完整标注；视频发布简介需再带一次 | ✅ README 已落 / ⏳ 随视频发布 |
| 项目演示视频 | 录制脚本与分镜见 [`docs/demo-storyboard.md`](demo-storyboard.md)，真实操作由 `scripts/demo.sh` 跑 | ⏳ 待录制上传 |
| 跨平台 CI 可跑（非本机自说自话） | `.github/workflows/ci.yml` 矩阵；本机曾 ubuntu 腿红（`DistributionOf` 用 `filepath.Base` 不认反斜杠），修后 commit `26bcb82` 的 check-runs 实测 **ubuntu + windows 双腿 success** | ✅ |
| 若用模型：可复现记录 + 厂商验证 | 主线不依赖模型，可豁免；AI 门面属后续加分 | 🔬 |
