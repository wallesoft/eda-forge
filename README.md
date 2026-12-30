# eda-forge

> 用嘉立创EDA（JLCEDA / EasyEDA）专业版**官方 CLI** 驱动桌面端的自动化插件 / 命令行工具，打通「设计现场 ↔ 物料台账」。
> 赛道：工具生态（插件 / CLI / SDK / 脚本）

[![CI](https://github.com/wallesoft/eda-forge/actions/workflows/ci.yml/badge.svg)](https://github.com/wallesoft/eda-forge/actions/workflows/ci.yml)

**统一参赛话题：#嘉立创EDA AI生态热身赛**

## 它能做什么（30 秒）
- **读**：工程快照 / 原理图摘要 / 网表下钻 / BOM 提取（进程内裁剪，真板不炸 token）
- **写**：画完图一键把 BOM 落成库存预约（分诊 existing/purchase → 冻结 → 实扣 → 红冲）
- **存**：`.eprj3` / `.eprj2` 快照归档（附 SHA-256 完整性校验）/ CLI 一条命令恢复到编辑器
- **测**：假 CLI 桩，无需真 EDA 也能跑全量测试

## 与官方 easyeda-cli-skill 的关系与差异
同为「官方 CLI 通道」的上层封装，但把它从「给模型现学的 SKILL.md」沉淀为「可复用、可测、可编程的 Go 插件/库」：

| 维度 | 官方 easyeda-cli-skill | eda-forge |
|---|---|---|
| 载体 | 给 AI 的 SKILL.md + 检测脚本 | 可复用 Go 插件 / CLI（程序化、可嵌入、可测） |
| 命令发现 | 每轮靠模型现学 `--help`/`doc` | 带护栏的运行时自发现 + `--help` 版本探针（确定性） |
| 读取体量 | 未针对 token 收口 | 进程内摘要/裁剪 + 两段式下钻 |
| 就绪/加载坑 | 泛化描述 | `waitForDocumentReady` 挂死等实测坑工程化兜底 |
| 测试 | 依赖真 EDA | 假 CLI 桩，脱真 EDA 全量可测 |
| 业务纵深 | 止于驱动 EDA | BOM→本地库存分诊→冻结→实扣→红冲 闭环 |

> 致谢：本项目参考了官方 [`easyeda/easyeda-cli-skill`](https://github.com/easyeda/easyeda-cli-skill)（Apache-2.0）的 CLI 用法与检测思路。

## 选题对标（工具生态赛道 #9）
本作品对标赛事灵感库「工具生态赛道」第 9 项——**事务级 MCP/SDK 底座 + 语义图按需切片 + 快照/回滚护栏**，并在其上串起 BOM→库存联动闭环。逐条命中映射、六条「不予立项」红线自检与**真机接入实证计划**详见 [`docs/topic-alignment.md`](docs/topic-alignment.md)。

## 复现指南（评审照做即可）

### 0. 前置
- **Go 1.25+**。
- 真 EDA 演示需：嘉立创EDA 专业版 **v4.1.70+**（推荐 4.1.118+），启动并打开任一工程。
- **没装 EDA 也能完整复现第 2 节的全量测试**（假 CLI 桩，不依赖真 EDA）。
- 定位 EDA CLI（优先级从高到低，三选一）：
  1. 环境变量 `LCEDA_PRO_PATH=<路径>/lceda-pro.exe`
  2. 自动探测常见安装位（`%LOCALAPPDATA%\Programs\lceda-pro\lceda-pro.exe`、`C:\Program Files\lceda-pro\lceda-pro.exe` 等）
  3. `lceda-pro` / `easyeda-pro` 已在 `PATH`

### 1. 构建 / 自检
```bash
go build ./...
go run ./cmd/edaforge doctor        # 定位 CLI + 连通自检；-json 出机器可读信封
```
预期：打印版本与人读结论。退出码约定 —— **0**=已连接 / **1**=定位或自检失败 / **2**=已定位但未连接（提示先打开编辑器）。

### 2. 全量测试复现（无需真 EDA）
```bash
go test ./...
```
预期：`edacli / ensureopen / stock / reserve / snapshot` 五包全 `ok`，共 **136** 顶层用例（含子测试计 145 项），`FAIL` 为 0。
竖切全链旗舰测——一条命令演示「打开图纸 → 提取 BOM → 一键预约」跨包接线：
```bash
go test ./internal/ensureopen -run TestFullPipelineEnsureOpenToReserve -v
go test ./internal/reserve    -run TestReserveEndToEnd -v
```
预期输出：
```
=== RUN   TestFullPipelineEnsureOpenToReserve
--- PASS: TestFullPipelineEnsureOpenToReserve (0.00s)
```

### 3. 读侧命令样例 + 预期结果（需真 EDA，编辑器已打开工程）
| 命令 | 作用 | 预期结果 |
|---|---|---|
| `edaforge sessions` | 列会话 | 含一条 `origin=user` 的存活 GUI 窗口 |
| `edaforge snapshot --latest` | 工程结构 + 图页清单 | 打印 readyState / 工程名 / 原理图与图页列表 |
| `edaforge summarize --latest` | 整板网表摘要 | 器件表 + net→pins 聚合，进程内裁剪到预算内（大板不炸 token） |
| `edaforge netlist --latest --net VCC` | 下钻单网络 | 该网络的 pin 清单 |
| `edaforge netlist --latest --designator D1` | 下钻单器件 | 该器件各 pin → 网络连接 |
| `edaforge invoke --latest "await eda.dmt_Project.getProjectInfo()"` | 任意 eda.* JS | 原始 JSON 结果 |

> 读侧命令均支持 `--session ID` 指定会话（否则 `--latest` 自动选 GUI 会话）与 `-json` 结构化输出。

### 4. 工程快照归档（archive：save / verify / restore）
`save` / `verify` 是纯文件操作，**无需真 EDA** 即可复现；`restore` 经官方 CLI `open --path` 把快照恢复到编辑器（需 EDA 运行）。
```bash
printf 'PK ...' > demo.eprj2                                        # 真实场景是编辑器里的工程文件
edaforge archive save   --dest snaps --label before-refactor demo.eprj2 # 归档 + 写 <快照>.json sidecar
edaforge archive verify snaps/demo_before-refactor_*.eprj2              # 缺 --sha 自动读 sidecar 核对
edaforge archive restore snaps/demo_before-refactor_*.eprj2             # 在编辑器打开，回新会话 id
```
预期：`save` 打印快照绝对路径 + SHA-256；`verify` 命中回「校验通过」退出码 `0`，篡改快照后回「校验不通过」退出码 `1`；`restore` 打印新 `sessionId`。归档名 = `原名_标签_时间戳.ext`（标签自动净化防路径穿越）。标志需置于路径前（Go flag 约定）。

### 5. 写侧批量改属性（batch-modify，需真 EDA）
`batch-modify` 经 `ensureopen.Manager.BatchModify` 按能力闸择路（Source 同源回读快路径 / canvas 兜底），一次改多个器件属性。前置校验（缺 `--project`/`--ops`、ops 文件不存在、JSON 非法、空数组）在定位 EDA 之前完成、零进程，可离线复现；真机端到端写入已在本机 lceda-pro 4.1.105 首验、4.1.140 复验达成（`path=source` 写后同源回读 `verified` + 二次 `--dry-run` 复核全 `SAME`）。加 `--dry-run` 则全程只读（对标选题 #9 的 Dry-Run 护栏）：仅回读每器件现值、标注 `CHANGE`/`SAME`/`MISS`，绝不落任何写操作，供改前确认影响面。
```bash
cat > ops.json <<'JSON'
[{"designator":"R1","prop":"Value","newValue":"10k"},
 {"designator":"C3","prop":"Value","newValue":"100nF"}]
JSON
edaforge batch-modify --project ./demo.eprj2 --ops ops.json          # 人读摘要表
edaforge batch-modify --project ./demo.eprj2 --page "页1" --ops ops.json -json
edaforge batch-modify --project ./demo.eprj2 --ops ops.json --dry-run   # 只读预览，绝不写入
```
预期：打印 `路径 : source|canvas` + `总计 / 成功 / 失败` + 逐条 `[OK/FAIL/OK?] 位号 prop = 值`（`OK?` = Source 路径写后回读未确认）；有失败退出码 `1`。`ops` 走 `--args` 结构化通道不进 JS 字面量、身份三元组经 `%q` 注入（防注入）。`--dry-run` 则额外打印 `模式 : dry-run（只读预览，未写入）` + `总计 / 将变更 / 找不到` + 逐条 `[CHANGE/SAME/MISS] 位号 prop: 现值 → 新值`。

### 6. 库存联动（reserve）
CLI `reserve` 子命令在路线图中（见 `CHANGELOG.md`）；当前以库 API 落定并被全链测固化，接线如下：
```go
client := edacli.NewClient(exePath, nil)
m := ensureopen.New(client)
session, page, _, _ := m.EnsureOpen(ctx, projectPath, "")                 // 打开 + 就绪 + 激活
bom, _ := client.Bom(ctx, session)                                        // 提取 BOM
res, _ := reserve.NewMachine(store).Reserve(ctx, bom, page.UUID, projectID) // 分诊 existing/purchase + 冻结
```
一键 `Reserve` = `Triage`（分诊）+ `FreezeReport`（冻结 existing 行）；后续 `Commit`/`Release`/`Reverse` 走冻结→实扣→红冲状态机。可复现验证见第 2 节两条测。

### 7. 一键端到端演示脚本（M7）
把上面所有能力串成一条命令，评审照跑即可（可顺带录屏）：
```bash
bash scripts/demo.sh                # 未开 EDA：只跑构建 + 全量离线测试 + 连接自检，优雅降级
bash scripts/demo.sh 你的工程.eprj2  # 连着 EDA：在工程「副本」上实跑下面全链路
```
脚本流程：`build` → `go test ./...` → `doctor` → `batch-modify --dry-run`（首跑即打开副本并读每器件现值） → `batch-modify`（实际写属性 + source 同源回读 verified） → 二次 `--dry-run`（应全 `SAME`，证明落盘） → `archive save` + `verify`（SHA-256） → `archive restore`（恢复到编辑器） → `snapshot`（读侧补充，best-effort）。

纪律：全程只操作传入工程的**副本**（`mktemp` 临时目录），绝不改原件；脚本退出自动清理副本。演示用的 `ops` 位号（`R1`/`C1`）若目标工程不存在，`--dry-run` 会如实标 `MISS`（不造假），其余步骤照常。编辑器**刚启动或刚升级**后首次 open 可能报 `BRIDGE_NOT_READY`（就绪窗口超时），脚本已内置一轮预热重试。演示打开的会话如需回收：`lceda-pro.exe session abort --session <id>`。

要录参赛演示视频？分镜表、旁白要点、**异常处理必拍镜头**与发布简介模板见 [`docs/demo-storyboard.md`](docs/demo-storyboard.md)。

### CI
push / PR 自动跑 **Linux + Windows** 双平台：`gofmt` / `go build` / `go vet` / `go test`（Linux 带 `-race`，两端带 `-cover`）。见顶部徽章与 `.github/workflows/ci.yml`。本机曾出现 ubuntu 腿 `test` 失败（windows 腿绿）：`DistributionOf` 原用 `filepath.Base`，POSIX 不认反斜杠，会把 Windows 路径整串当成文件名。已改为显式扫 `/` 与 `\` 取主干并补回归用例，双腿实测 success。

## 能力清单（稳定 / 🔬实验性）
- 稳定只读：`project.snapshot`、`sch.summarize`、`sch.netlist`、`bom.extract`、`project.path`、`doc`。
- 稳定写侧：`schematic.reserve`、`project.saveSnapshot` / `restore`。
- 🔬实验性（opt-in）：`sch.batchModify`、`lib.upsert`、`pcb.probe/drc`。

## 路线图 / 边界 / 许可
- 路线图见 `CHANGELOG.md`；目标验收表与可运行案例见 [`docs/acceptance.md`](docs/acceptance.md)。
- 边界：危险/写命令面须用户明示；库存侧开源版为仓内精简参照，生产可换真后端。
- License：Apache-2.0（见 `LICENSE`）。

---

**参赛话题（完整保留）：#嘉立创EDA AI生态热身赛**
