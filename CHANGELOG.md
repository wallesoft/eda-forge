# Changelog

本项目所有值得注意的变更都会记录在此文件。
格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

> 本项目按里程碑小步移植（非一次性交付）。当前进度：**M0 / M1 / M2 / M3 / M4 / M5 / M6 已交付**（M3 写侧 / M5 快照均含副本真机端到端实证）；M7 一键演示脚本 `scripts/demo.sh` 已落地（副本真机全链路实跑通过），余录屏与作品提交见文末路线图。逐项能力与验收对应关系见 [`docs/acceptance.md`](docs/acceptance.md)。

### M0 · 立项 & 开源骨架
- 仓库结构、中文 README、Apache-2.0 许可、CI（Linux + Windows）骨架。

### M1 · 读侧能力移植（`internal/edacli` + `cmd/edaforge`）
- 官方 CLI 底座：`Locate`（环境变量 → 常见安装路径 → PATH 三级定位、双版并存消歧）、`Detect`（`--help` 版本探针 + 最低版本闸）、`Doctor`（连通自检并入版本探针）；外部进程调用全过 `Runner` 注入缝，脱离真 EDA 可测。
- invoke 护栏：超时三闸收敛、`--args` 必须 JSON 对象、代码超 16KB 自动落临时文件用完即删、`EXECUTION_ERROR` / `ok=false` 统一可读化上抛。
- 读侧能力：`snapshot`（工程信息 + 原理图/图页清单）、`summarize`（网表在 EDA 进程内裁剪 + Go 侧 `EnforceBudget` 二次收敛，大板不炸 token）、`netlist`（net/designator 下钻，走 `--args` 结构化通道免注入）、`bom.extract`（按 C 码聚合、未编码退位号各成一行）。
- CLI 入口：`doctor` / `sessions` / `invoke` / `snapshot` / `summarize` / `netlist`（`--latest` 自动选 GUI 会话、`-json` 机器可读）。
- **真机端到端实证（M3/M5 验收闭合）**：本机 lceda-pro 4.1.105 连着下，在工程**副本**上实跑——`batch-modify` 走 `path=source` 写 R1/C1 并同源回读 `verified`，事后独立 `--dry-run` 复核转 `SAME`；`archive save→verify→（发散副本）→restore→回读` 全链路通过，快照归档态与已发散工作副本可区分。真机跑同时暴露并修正 `snapshot` 读侧 JS 的**分组括号错位**（`cond ? String(await x())): 'unknown'` 把 `: 'unknown'` 甩到分组外→ `SYNTAX_ERROR`）——此 bug 因 Go 单测走假 Runner（从不解析这段 JS）而长期未被发现，正好印证「禁用假结果、必须真机实证」红线。
- 单元测试覆盖定位 / 版本探针 / 信封解析 / invoke 护栏 / 四个读侧原语的解析与预算收敛。

### M2 · 仪式底座 ensureOpen（`internal/ensureopen`）
- `EnsureOpen` = `ResolveSession → WaitReady → WaitPages → 选页 → ActivatePage` 一次调用到位；多页未指定探当前页、探不到回反问信号交上层澄清而非瞎猜。
- 就绪 / 加载坑工程化兜底：`waitForDocumentReady` 在已激活页永不返回 → 独立 5s 短预算、无论成败降级放行不挂死；ready 后图页清单晚到用轮询水合证实；stale 会话识别后重走一次。
- 集成测试（全链假 CLI 状态机）固化完整仪式时序与前置闸（`origin=user` alive 会话 + ready 后非空页）。

### M3 · 写侧 sch.batchModify（`internal/edacli` + `internal/ensureopen`，进行中）
- `SourceCapable` 能力闸：用 `doc api --class-name SCH_SourcePrimitiveComponent`（不需编辑器在跑）探是否下发 `update` 方法，判定能否走 Source 写快路径；`sourceCache *bool` 惰性缓存（指针区分「没探过」/「探过但不支持」，与 `Detect` 的 `--help` 分层同源）；任何探测失败保守回 false 让上层回落 canvas 兜底，保证零回归。
- 单元测试：探到 update→true 且入参带 `--class-name`、无 update→false、进程错误/信封失败/裸文本/非 JSON/空 methods 均→false、缓存命中只探一次（true 与 false 皆缓存）。
- `ensureopen` `ResolveSourceIdentity` 身份三元组解析（M3 片2）：复用 ResolveSession + WaitReady 底座、**不做图页激活**，一次 invoke 枚举 `getAllSchematicsInfo` + `getCurrentProjectInfo`（JS 侧轮询到水合）拿回 `{projectId, schematicName, pageName}`。选页纪律对齐 EnsureOpen：指定名精确命中（大小写不敏感）、唯一页直选、找不到回可读错、跨原理图同名回 duplicate、多页未指定回 ambiguous 反问信号（`*NeedPageSelectionError`，绝不静默取首张）；死会话重试一次但选页反问不重试。新增 8 测（含免激活链路无 `openDocument` 实证）。
- `ensureopen` `BatchModifySource` 写侧快路径（M3 片3）：先解身份三元组再一次 invoke 逐 op 跑 `get(designator)→取 primitiveId→update(primitiveId,properties)→get 回读校验`。本机大陆版两条硬事实驱动的设计（真机定档）：无可用 persist 屏障→用写后同源 get 回读替代；update 强制 primitiveId（designator 只 get 侧认）→必先 get 拿 id。身份三元组经 `%q` 注入（枚举后受信）、operations 走 `--args` 结构化通道（免拼进 JS 字面量免注入）；结果聚合成 `ModifySummary{results,total,modified,failed,path:"source"}`，单 op 失败只记该条不影响其余。新增 3 测（接线：ops 只进 --args 不进 --code、身份注入 --code、Path=source、verified 回读解析、免 openDocument；空 ops 零进程；身份前置失败不发写）。
- `ensureopen` `BatchModifyCanvas` + `BatchModify` 分发器（M3 片4）：`SourceCapable` 未命中时回落 canvas 写路径（零回归）——复用读侧同一套 `EnsureOpen` 激活仪式确立「已打开且激活目标页」的会话，再一次 invoke 逐 op `getNetlist` 建 designator→primitiveId 映射 + `sch_PrimitiveComponent.modify`（canvas 无同源回读，Path 恒 `canvas`、Verified 恒 false）。`BatchModify` 为写侧统一入口：能力闸命中走 Source、否则走 canvas；单次上限 100 条、空列表零进程前置拦截；选页不确定透传 `*NeedPageSelectionError`（绝不静默改首张）。新增 4 测（择路 canvas 含 openDocument 激活实证 + ops 走 --args 不进 --code；择路 Source 免激活带 verified；空/超限拦截零进程；canvas 透传 ambiguous 反问不发写）。
- `edaforge batch-modify` 命令（M3 CLI 接线）：把写侧 `BatchModify` 接成「一条命令」（`cmd/edaforge`）。`--project <eprj> [--page 名] --ops <ops.json>`，ops.json = `[{designator,prop,newValue},...]`；读文件 + JSON 解析 + 缺参/空列表等前置校验全在 `edacli.Locate` 之前完成（零进程，已用构建二进制离线实证 5 类拦截），随后交 `ensureopen.Manager.BatchModify` 按能力闸择路（Source 同源回读 / canvas 兜底）。输出人读摘要表（Path / 总计 / 成功 / 失败 + 逐条状态，source 未回读标 `OK?`）或 `-json`；有失败退码 1。真机端到端写入留任务 214。
- `batch-modify --dry-run` 只读预览（M3 护栏）：对标官方选题 #9「Dry-Run 预览」。`ensureopen` 新增 `BatchModifySourceDryRun` / `BatchModifyCanvasDryRun` / `BatchModifyDryRun` 统一入口（与 `BatchModify` 同能力闸择路）——逐 op 仅 `get` / `getNetlist` 取现值、标注 `CHANGE`/`SAME`/`MISS` 与「是否会变」，脚本绝不含 `.update(` / `.modify(`（假桩测试静态断言 get-only）。CLI 输出 `模式: dry-run（只读预览，未写入）` + 将变更/找不到计数。`ModifyResult` 加 `Current`/`WillChange` 两字段（写侧不填→零值、向后兼容）。新增 3 测（source get-only 免激活、canvas get-only 仍走 EnsureOpen、空/超限零进程护栏）。

### M4 · BOM → 库存联动 reserve（`internal/stock` + `internal/reserve`）
- mini 库存参照：`Store` 可换后端契约 + `MemStore`（纯 Go 内存、并发安全）/ `SQLStore`（基于 `database/sql`、不绑定具体驱动）+ 规范 SQLite DDL；仓体保持零第三方依赖。
- 分诊 `Triage`：existing / purchase 分类 + 不足自动拆分落 purchase，只读规划、天然满足「无负库存」不变量（0≤OnHand≤Available、OnHand+Shortfall=Qty）。
- 状态机 `Machine`：冻结（防超卖、整单原子回滚）→ 实扣（Stock 与 Frozen 成对降）→ 释放 → 红冲（回升总库存），沿任一循环精确还原、无孤儿占用；`Reserve` 一键入口串 Triage + 冻结。
- 端到端假桩测：`client.Bom → Reserve → Commit/Reverse/Release` 全接线（部分可用拆分、无码整行入购、全圈还原）。

### M5 · `.eprj2` 快照归档 / 恢复（`internal/snapshot`，进行中）
- `snapshot.Save`：把源 `.eprj2/.eprj3` 工程文件单文件归档到 destDir，目标名 `原名[_标签][_时间戳].ext`（时间戳秒级）；边复制边流式算 SHA-256，回 `Info{snapshotPath,sourcePath,sizeBytes,sha256,createdAt}`。纯标准库、无编辑器会话依赖（源路径显式给定）；非 `.eprj2/.eprj3`、目录、缺失、空参均前置拦截，半截快照自动回滚删除。
- `snapshot.Verify`：重算快照 SHA-256 与期望值比对（归档/传输完整性核对）；`sanitizeFilename` 将标签压成文件名安全片段（保留字母数字/`-`/`_`/中文，路径分隔符与空格转下划线，防标签污染名或穿越）。
- 新增 8 测（往返一致 + SHA-256 与独立算法比对、篡改检出、错扩展/目录/缺失/空参拦截、标签防路径穿越）。
- `snapshot.Restore`（M5 片2）：与 Save 对称的恢复侧——用官方 CLI `open --path` 把快照文件在编辑器打开并回新会话 id（`RestoreInfo{sessionId,projectPath}`）。纯前置校验（空参/不存在/目录/非 .eprj2·.eprj3）零进程；真打开经传入的 `*edacli.Client`（可注假 Runner，脱真 EDA 亦测命令构造与 sessionId 解析）。新增 3 测（7 子例：happy 断言 `open --path <ToSlash 绝对路径>` 恰好一次；空/缺/目录/错扩展/nil 客户端均零进程拦截；open 失败/无 sessionId 包「恢复打开失败」）。
- CLI `archive save / verify / restore`（M5 片3）：把快照库能力接成「一条命令」（补齐 222/223 验收，命令面 `cmd/edaforge`）。`save` 调 `snapshot.Save` 并同目录写 `<快照>.json` sidecar（存 Info）；`verify` 缺 `--sha` 时自动读 sidecar 核对，命中退 0 / 不匹退 1；`restore` 经 `edacli.Locate` + `snapshot.Restore` 在编辑器打开。save/verify 纯文件操作，已用构建出的二进制在临时 `.eprj2` 上实跑端到端（归档→自动校验通过→篡改→校验不通过）。同步修正 usage 与 README 「复现指南」（新增 archive 章节；订正过时用例数 102→133；`archive` 与读侧 `snapshot` 概念区分）。

### M6 · 测试 · 文档 · CI（已交付）
- `.gitattributes`（`* text=auto eol=lf`）+ CI 双平台加固：Linux 跑 `go test -race -cover`、Windows 跑 `go test -cover`（race 需 CGO，仅 Linux 开以免无 gcc 误红）。
- 竖切全链集成测 `TestFullPipelineEnsureOpenToReserve`：一台假 CLI 串「打开图纸 → 提取 BOM → 一键 Reserve」跨包接线，覆盖被复用底座调用序列。
- README 扩写「复现指南」（前置 / EDA 定位 / 构建自检 / 无 EDA 全量测试 / 真 EDA 读侧命令与预期 / 写侧库 API）。
- 新增 `docs/acceptance.md`：V1–V19 目标验收表（脱敏、逐行映射真实 `go test` 证据、诚实标态）。
- 新增 `docs/topic-alignment.md` 选题对标：声明工具生态赛道归属、逐条对标官方 #9（事务级 MCP/SDK 底座）、六条「不予立项」红线自检、真机接入实证计划；README 加对标指针与 `.eprj3` 口径；acceptance V14 刷新为「快照已落/恢复待」、补 TC5 快照例、总数 102→130。
- 交付时全量 **102 测绿**（edacli 40 + ensureopen 30 + stock 14 + reserve 18；后续 M3/M5 续增，现总数见本文首）。

### M7 · 演示脚本与作品提交材料（进行中）
- 新增 `scripts/demo.sh`：评审照跑即可的一键端到端演示。无真 EDA 时优雅降级为「构建 + 全量离线测试 + 连接自检」；连真 EDA 且传入 `.eprj2` 时，在工程**副本**上实跑「`--dry-run` 预览 → 实际写属性 → 二次 `--dry-run` 复核 SAME → `archive save`+`verify`（SHA-256）→ `archive restore` → 读侧 `snapshot`」全链路，副本与临时快照随脚本退出自动清理、绝不改动原件。本机 lceda-pro 4.1.105 首验全链路实跑通过，编辑器升级至 4.1.140 后复验仍绿（写 R1/C1 → `verified` → 二次预览全 `SAME` → `verify` 校验通过 → `restore` 回新会话）。
- `scripts/demo.sh` 加入首轮 **预热重试**：实测发现编辑器刚启动/刚升级后首次 open 会超出单次就绪窗口报 `BRIDGE_NOT_READY`，重试一次即通。
- 新增 `docs/demo-storyboard.md` 录制分镜：逐镜画面/旁白/预期回显、异常处理必拍镜头（非法 JSON / 空 ops / 不存在位号标 MISS / 篡改快照 verify 不通过，均已实测退出码）、完成情况与限制口播稿、含话题标签的发布简介模板与发布前自检清单。
- 对照赛事提交硬要求自查并修正文档失真：README 用例数 133 → **实测 136 顶层（含子测试 145）**；写侧「真机端到端见路线图任务 214」改为已达成；`docs/acceptance.md` §4 拆「≥3 测试案例（TC1–TC5）/ 安装步骤与预期结果 / 必带话题 / 演示视频」逐行据实标态，“实质接入”行 🔧 → ✅。
- 修复跨平台 CI：ubuntu 腿 `test` 持续失败（windows 腿绿，Actions 页按矩阵整体显示 failed）。根因：`DistributionOf` 用 `filepath.Base` 取主干，POSIX 不把 `\` 当分隔符，遇 Windows 反斜杠路径整串返回。改为显式扫描 `/` 与 `\`、去 `.exe` 后再判发行牌，`TestDistributionOf` 补 3 条跨平台回归用例；本机用 POSIX 语义复现旧实现反证——旧代码在 Linux 上必然把整条 Windows 路径当作发行牌，`GOOS=linux`/`darwin` 交叉 `go build` + `go vet` 通过，推送后已以公开 check-runs 核验：commit `26bcb82` 下 `build-test (ubuntu-latest)` 与 `build-test (windows-latest)` 均 completed/success（此前 33 次 run 的 ubuntu 红转绿）。
- 待办（人工）：演示录屏上传（简介需带 #嘉立创EDA AI生态热身赛）+ 赛事作品提交。

### Fixed
- `.gitignore`：`eda-forge` / `edaforge` 加根锚定 `/`，不再误伤源码目录 `cmd/edaforge/`（此前导致 CLI 入口未入库）。

---

## 交付自查清单

对标赛事评审硬要求（详见 `docs/acceptance.md` §4）：

- [x] GitHub 公开仓 + 真实连续小步开发记录（见 `git log`）
- [x] 中文 README（含评审照做即可的复现指南）
- [x] Apache-2.0 许可（见 `LICENSE`）
- [x] 目标验收表（`docs/acceptance.md`，已脱敏）
- [x] ≥3 个可运行测试案例（TC1–TC5，均为真实 `go test` 命令）
- [x] 跨平台 CI 可跑（Linux + Windows，Linux 带 `-race`）
- [x] 全量测试脱真 EDA 可跑（136 顶层用例 / 含子测试 145，假 CLI 桩 / 临时目录）
- [x] 脱敏达标（无凭据 / 私有路径 / 外部仓名；仓内 grep 零命中）
- [x] 一键端到端演示脚本 `scripts/demo.sh`（无 EDA 跑离线全量；连真 EDA 在副本上跑预览→写→复核→归档→恢复全链路，本机实跑通过）
- [x] 参赛话题 #嘉立创EDA AI生态热身赛 已完整写入 README 首屏与页尾
- [ ] 演示视频录制与上传（分镜/旁白/异常处理必拍镜头见 `docs/demo-storyboard.md`；发布简介需再带一次话题标签）
- [x] 写侧 `sch.batchModify`（M3）、`.eprj2` 快照 / 恢复（M5）—— 代码已落 + 副本真机端到端已验（source 回读 verified + archive 往返，本机 lceda-pro 4.1.105 首验 / 4.1.140 复验）

---

## 路线图（按里程碑小步移植，待办）

- **M3 写侧** `sch.batchModify`：Source API 快路径（能力闸/三元组/同源回读写流）+ canvas 兜底已落码 + `.eprj2` 副本真机端到端已验（写 R1/C1 → `path=source` 回读 verified → 二次 dry-run 复核 SAME）。
- **M5** `.eprj2` 快照归档 / CLI 一条命令恢复到编辑器：`snapshot.Save`/`Verify`/`Restore` 已落 + 副本真机往返已验（save→verify→发散→restore→回读，快照态与发散副本可区分）。
- **M7** 一键演示脚本 `scripts/demo.sh` 已落；余演示视频与作品提交。
- **库存联动完整版**（mini 参照之上的仓外业务后端）：FIFO 存储格扣减 / 出入库流水 / 三账一致 / re-extract 幂等 / 未归组迁移。
