# Changelog

本项目所有值得注意的变更都会记录在此文件。
格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### Added
- 立项骨架：仓库结构、README、Apache-2.0 许可、CI（Linux + Windows）占位。
- `internal/edacli`：官方 CLI 底座第一片——`Locate`（env → 常见安装路径 → PATH 定位，双版并存消歧）、`Detect`（`--help` 版本探针 + 最低版本闸）、`Doctor`（`doctor` 连通自检并入版本探针与人读结论）、统一 JSON 信封解析（兜 `EXECUTION_ERROR` 裸文本与 `ok=false`）；外部进程调用全过 `Runner` 缝，脱离真 EDA 可测。
- `cmd/edaforge doctor`：接 CLI 入口，支持 `-json` 机器可读输出；退出码 0=已连接 / 1=定位或自检失败 / 2=已定位但未连接（提示先打开编辑器）。
- `cmd/edaforge sessions` / `invoke`：会话枚举与在会话内执行 eda.* JS 的自跑入口（`--latest` 自动选 GUI 会话，代码走位置参数/stdin，支持 `--args`/`--timeout`，无会话/缺 session 优雅降级）。
- `internal/edacli` invoke 护栏（M1 片2）：`Invoke`/`InvokeWithTimeout`/`InvokeInto`/`InvokeIntoWithTimeout`/`InvokeWithArgs` 全形态——空 sessionID/空代码预校、超时三闸收敛（默认 30s、上限 30min、进程外闸 = 内层 + 5s slack）、`--args` 必须是 JSON 对象、代码超 16KB 自动落 `--code-file` 临时文件用完即删；新增 `Sessions` 解析编辑器会话（含用户 GUI 窗口）。
- `internal/edacli` project.snapshot（M1 片3）：`Snapshot` 单次 invoke 读齐 `readyState` + 工程信息（原始 JSON 保留）+ 原理图/图页清单（`dmt_Schematic.getAllSchematicsInfo` 实测形状 name/parentBoardName/page[].{uuid,name}）；`PageCount` 汇总；ensureOpen 前作用在已加载会话，非 ready 时以 `readyState` 提示而非误判空清单。
- `cmd/edaforge snapshot`：`--session ID`/`--latest`（默认开）自动选 GUI 会话、`-json`；打印就绪态/工程名/原理图与图页清单。
- `internal/edacli` sch.summarize（M1 片4）：`Summarize` 单次 invoke 读当前激活图页网表，裁剪在 JS 侧进程内完成（器件表 + net→pins 聚合，各自截样：器件 ≤150、网络 ≤50、每网络 pin ≤40），大原文不跨进程回传；`Summary` 结构字段 + `EnforceBudget` Go 侧防御性二次收敛（预算上限且置 `Truncated`，网络样本按键升序截断保证可复现）+ `NetList`；图页未激活时依赖 invoke 护栏将 `DOCUMENT_NOT_ACTIVE` 可读化上抛（完整激活仪式于 M2 补齐）。
- `cmd/edaforge summarize`：`--session ID`/`--latest`（默认开）自动选 GUI 会话、`-json`；打印器件/网络计数与样本清单（悬空器件提示）。
- `internal/edacli` sch.netlist 下钻（M1 片5）：`Netlist` 三态——无 net/designator 回结构自检（顶层键/器件数/pin 总数）、`net` 回该网络的 pin 清单（截样 ≤300）、`designator` 回该器件 props + 各 pin→网络连接；统一自描述体 `NetlistResult`（按 `Mode` 取字段）。net/designator **走 `--args` 结构化通道**（代码内读 `__CLI__.args`）而非拼进 JS 字面量，从根上免掉注入面；不回原样网表（token 红线）。
- `cmd/edaforge netlist`：`--net 名`/`--designator 位号`/`--session ID`/`--latest`（默认开）/`-json`；分态打印自检摘要、网络 pin 清单或器件连接表（键升序保证可复现）。
- `internal/edacli` 单元测试：版本比较、发行版判定、`--help` 探针、doctor 连通/未连通/进程失败、`EXECUTION_ERROR` 与 `ok=false` 可读错误、env 定位与无效回退、invoke 入参形状/超时收敛/`--args` 校验/大小代码通道切换与临时文件清理/`InvokeInto` 反序列化/`Sessions` 解析、snapshot 解析/空 session 护栏/空工程/`EXECUTION_ERROR` 可读回传、summarize 解析/空 session 护栏/`EXECUTION_ERROR` 可读回传/`EnforceBudget` 器件与网络截断/`NetList` 排序、netlist 三态（overview/net/component）解析/位号查无回错/空 session 护栏/`EXECUTION_ERROR` 可读回传/`--args` 结构化传参断言。
- `internal/edacli` `Open` / `NewClient`（M2 片1）：`Open` 封 `open --path`→sessionId（注明仅代表会话建立、内容仍在异步加载）；`NewClient(exe, run)` 作显式注入接缝（单测喂假 Runner / 调用方自带进程策略）。
- `internal/ensureopen` resolveSession（M2 片1，仪式底座第一步）：`Manager` 带会话复用缓存；空 `projectPath` 走「解读用户当前 GUI 工程」——取 `origin=user` 且 `alive` 的会话（次选 Path 未知的存活会话），只读不代开，找不到回可读错引导；带路径先校验文件存在 + 归一化匹配复用，无匹配才 `Open` 新建并入缓存；`DropSession` 供后续失效重试；`normPath` 统一盘符/大小写/斜杠形态。
- `internal/ensureopen` 单元测试：复用用户 GUI 会话 / 按路径命中复用不重复 open / 无匹配走 open 新建并带 `--path` / 无存活用户会话报可读错且不误 open / 不存在路径先于起进程拦截（零调用）——经 `edacli.NewClient` 注入假 Runner 脱离真 EDA。
- `internal/ensureopen` `WaitReady`（M2 片2，读取侧第一道闸）：轮询 `dmt_Project.getReadyState()` 到 `ready`——`open` 返回 sessionId 只代表窗口建立、工程内容仍在异步加载，早期返 notLoaded/loading。默认 1s 间隔 / 40s 预算（`pollInterval`/`readyBudget` 抽为字段，单测调小免真等、且预算须 < `edacli.CallTimeout`）；空 sessionId 前置拦截不起进程；invoke 首次失败即包装上抛不空转。禁用固定 sleep（加载耗时随工程大小波动）。
- `internal/ensureopen` 单元测试（片2）：notLoaded→loading→ready 序列轮询到就绪 / 已 ready 单次即返且探针 `getReadyState` / 始终未就绪按预算超时回可读错 / 空 sessionId 零进程调用 / `EXECUTION_ERROR` 首失败即上抛——经 `edacli.NewClient` 注入假 Runner 固化时序。
- `internal/ensureopen` `ListPages` / `ActivatePage`（M2 片3，图页激活闸）：`ListPages` 封 `getAllSchematicPagesInfo` 枚举原理图图页（列出 ≠ 已打开）；`ActivatePage` 先 `openDocument`（uuid 走 `__CLI__.args` 结构化通道，免注入）同步激活，再尽力探一次 `waitForDocumentReady`——但该 API 图页已激活时永不返回，只给 5s 短预算、无论成败都放行（openDocument 后即可读），把不可靠的 wait 类 API 挡在仪式链关键路径外。空 sessionId/uuid 前置拦截。
- `internal/ensureopen` 单元测试（片3）：ListPages 解析/空会话护栏；ActivatePage uuid 经 `--args` 不进 `--code`（防注入断言）/ `waitForDocumentReady` 挂起时降级放行且带 5s 短超时 / `openDocument` 失败即上抛不空跑 wait / 空 uuid·session 零进程调用。
- `internal/ensureopen` `WaitPages`（M2 片4，枚举水合轮询）：`getReadyState=ready` 与图页清单填充是两个异步事件，ready 后清单仍可能晚 1~2s 才非空——单次空枚举不可当「工程无图页」终答。`WaitPages` 复用 `ListPages` 轮询到非空即返（命中即 break，预算耗尽仍空才回可读错）；invoke 错误立即上抛不空转。固化「空=不存在需用重试窗口证实」的不变量。
- `internal/ensureopen` 单元测试（片4）：空/空/非空 序列轮询到水合后返回 / 首轮即非空只调一次 / 始终空按预算定论「无图页」（多轮非首空即判）/ `ListPages` 报错首次即上抛不空转。
- `internal/ensureopen` `EnsureOpen`（M2 片5，仪式链端到端收口）：组合 `ResolveSession → WaitReady → WaitPages → 选页 → ActivatePage` 一次调用到位。选页策略——指定 `pageName` 精确匹配（重名报 `NeedPageSelectionError{duplicate}`）、单页直取、多页未指定则探当前页（`getCurrentSchematicPageInfo`）命中即复用、探不到回 `NeedPageSelectionError{ambiguous}` 交由上层反问用户而非瞎猜；`annotateBoards` 只读补标所属原理图/板名（失败静默跳过）。stale 会话（`SESSION_NOT_FOUND`/closed）经 `isStaleSessionErr` 识别后 `DropSession` 重走一次。`NeedPageSelectionError` 是反问信号非硬失败，文案刻意避开 session/not found/closed 关键词以免误触发重试。
- `internal/ensureopen` 集成测试（片5）：全链假 CLI 状态机（按 `--code` 分派 getReadyState / getAllSchematicPagesInfo / getAllSchematicsInfo / getCurrentSchematicPageInfo / openDocument / waitForDocumentReady）覆盖单页直取、按名命中、名不存在、多页歧义反问、重名、探当前页复用、stale 会话重试、复用 user 会话不重复 open 等完整调用序列，固化仪式链时序与前置闸喂足（origin=user alive + ready 后非空页）。
- `internal/edacli` `Bom`（M4 片1，bom.extract）：`sch_Netlist.getNetlist()` 在 EDA 进程内按 C 码聚合成结构化物料清单（元件/位号/封装/C 码），只回紧凑清单不含网络连接（与 summarize/netlist 互补）。同一 C 码的位号归并为一行（`Designators` 升序保留全部位号供溯源、`Qty` 为需求数）；未编码的退用位号作键各成一行（不把不同的无码料错误合并，保证无遗漏/无重复）；C 码兼容 `Supplier #JLCPCB`/`LCSC`/`C#`/`Supplier #LCSC` 多个属性名。`CodedCount` 现成供下游分诊（existing/purchase）。token 红线同 summarize：聚合与截样（≤200 行）在 JS 侧就地完成，Go 侧 `EnforceBudget` 再套一道防御性收敛（`ItemCount`/`CodedCount` 仍反映全量）。图页未激活时由 invoke 护栏可读化上抛，配合 ensureopen 先激活再读。
- `internal/edacli` 单元测试（M4 片1）：Bom 解析行/字段映射与 getNetlist 探针断言 / 空 sessionID 护栏零进程调用 / `EXECUTION_ERROR` 保留可读上下文上抛 / 行超预算截到 200 且保留全量计数 / `SortDesignators` 位号升序。真工程验收（抽取无遗漏/无重复/C 码可溯源）随 M4 片5 端到端补齐。
- `internal/stock` mini 库存参照（M4 片2）：仓内自足、可换真后端的最小库存/预约底座。`Store` 接口为可换后端契约；`Part` 携带三态口径（`Stock` 总库存/`Frozen` 已冻结，`Available()` 派生且夹到 0）、`Reservation` 按原理图（`SchematicRef`）归组、`ResState` 词表 reserved/committed/released/reversed。两个实现：`MemStore`（纯 Go 内存参照，开箱即跑即测、零依赖、并发安全、ID 单调自增）与 `SQLStore`（基于标准库 `database/sql`，不 import 具体驱动——集成方 blank-import modernc.org/sqlite 或 mattn/go-sqlite3 传好 `*sql.DB` 即落真库，仓体保持零第三方依赖）。`schema.go` 给规范 SQLite DDL（parts/reservations 两表 + 索引，全 IF NOT EXISTS 幂等）作为对接真后端的契约。冻结→实扣→红冲状态机推进属 M4 片4，本底座只给模型/schema/CRUD 骨架。
- `internal/stock` 单元测试（M4 片2）：MemStore 行为测——Part CRUD与整体覆盖 / Available 夹 0 / ListParts 升序 / 预约行全生命周期（默认 reserved、按图筛选、改态、非法态拒、未命中 ErrNotFound） / 接口契约路径。SQLStore 用一个记录/脚本型假 `database/sql` driver（纯标准库）验证——`Migrate` 确实下发 3 条建表 DDL / `UpsertPart` 发 `INSERT ... ON CONFLICT(ccode)` 带参数化五列 / `GetPart` 扫描行与无行误命中 / `AddReservation` 回自增 ID / `SetReservationState` 走 RowsAffected==0→ErrNotFound。真 SQLite 驱动端到端行为随 M4 片5 集成补齐。
- `internal/reserve` `Triage`（M4 片3，existing/purchase 分诊）：BOM→库存联动的编排层（新建包，依赖 edacli+stock、无环）。把 `edacli.Bom`（经 `DemandsFromBom` 转 `Demand`）与 `stock.Store` 的只读可用量结合，先做去重聚合（同 C 码优先做键、大小写不敏感，无码退名称，qty≤0 丢弃），再逐行分诊：命中建档料则可占 `OnHand=min(Available, Qty)`、不足部分转 `Shortfall` 自动落 purchase，无码/未命中整行入 purchase。分诊是**只读规划**（仅 `GetPart`、绝不写库存，占用/出库推进属片4），可反复预览且天然满足「无负库存」不变量（恒有 0≤OnHand≤Available、OnHand+Shortfall=Qty）。`Report` 提供 `Existing()/Purchase()/FullyCovered()` 桶视图与需求/可占/需购合计，供齐套/缺料看板消费。`available` 抽为内部 `lookup` 接口，使核心逻辑可脱离真库存单测且便于错误注入。
- `internal/reserve` 单元测试（M4 片3）：全命中 existing 齐套 / 空库存与无码全转 purchase / 部分可用拆分且断言不超占、无负数、可占+需购=总需求 / 同 C 码大小写不敏感聚合 / 无码退名称合并与异名分行 / qty≤0 跳过与空需求报 ErrEmptyDemand / 行序按首现稳定 / `available` 错沿链上抛 / `DemandsFromBom` 映射与 nil 安全。
- `internal/reserve` `Machine` 状态机（M4 片4，冻结→实扣→红冲）：在 `stock.Store` 之上组合预约占用一致性。记账口径（Available=Stock−Frozen）：`Freeze(q)` reserved 时 Frozen+=q（占用可用）；`Commit` reserved→committed 时 Stock−=q且Frozen−=q（投产实扣，可用不变）；`Release` reserved→released 时 Frozen−=q（未实扣前撤销，归还占用）；`Reverse` committed→reversed 时 Stock+=q（红冲把出库量补回总库存）。沿 reserved→committed→reversed 或 reserved→released 走完一圈 Part 精确还原，满足「三态流转占用一致/红冲可撤销还原/无孤儿占用」。非法迁移先拒后动（读回当前态校验），改态失败即反向回补库存副作用；`Freeze` 防超卖（Available<qty 拒且零改动）、先加冻结再落预约、预约写入失败回退冻结；`FreezeReport` 把分诊报告全部 existing 行全有或全无地冻结（任一行失败则回滚本次已冻行）。为此给 `stock.Store` 补 `GetReservation(ctx,id)`（状态机按 ID 读回当前态进迁移校验的自然对偶，MemStore/SQLStore 均已实现）。真库跨行事务原子性留 M4 片5 经 `SQLStore.DB().Begin` 收口。
- `internal/reserve` 状态机单元测试（M4 片4）：冻结占用与四类护栏（超可用/无码/未建档/qty≤0 均拒且零改动）/ 三态记账口径与全圈还原 / 非法与双重迁移幂等（重复 Commit 不二次抖库存）/ `FreezeReport` 正常与超量回滚不残留有效占用 / `failStore` 注入验证 Freeze 回退冻结、Commit 回补库存（无孤儿占用）。全量 99 测绿（edacli 40 + ensureopen 29 + stock 14 + reserve 16）。
- `internal/reserve` `Machine.Reserve` 一键入口（M4 片5）：「画完图一键落库存预约」——把 `*edacli.Bom` 一次调用走完 `Triage`（分诊）+ `FreezeReport`（冻结 existing 行），返回 `ReserveResult{Report, FrozenIDs}`（报告含需购缺口，purchase 行不占库存只展示）。调用方只需给原理图归属（schematicRef）与可选项目（projectID，0=未归组走兑底）；空 BOM 回 ErrEmptyDemand、冻结中途失败由 FreezeReport 保证回滚后原样上抛。至此 M4 「bom.extract → 分诊 → 冻结 → 实扣 → 红冲」闭环全部打通。
- `internal/reserve` 假桩端到端集成测（M4 片5）：`e2e_test.go` 用假 `edacli.Runner`（断言走 `invoke --code` 含 `getNetlist` 的 BOM 提取路径并回放已聚合的 BOM 信封）起链，验 Go 侧 `client.Bom → Reserve → Commit/Reverse/Release` 全接线：部分可用拆分（C1 全占、C2 缺 1 转购、无码 LED 整行采购）、冻结后总量不变只增冻结、预约按图归组且项目正确、实扣/红冲/释放全圈后两料回到初始且无孤儿 reserved；另测空 BOM 一键→ ErrEmptyDemand 且零预约零改动。诚实边界：EDA 内 JS 聚合逻辑属 edacli 单测（stub）覆盖，本测把 CLI 进程假桩为已聚合信封，验的是编排接线而非重跑 JS。全量 101 测绿（edacli 40 + ensureopen 29 + stock 14 + reserve 18）。
- `.gitattributes`（M6 片1）：`* text=auto eol=lf` 统一源码行尾为 LF，并对 exe/dll/图片/压缩包等标注 binary 不转换。这是让 Windows runner 上 `gofmt -l` 不把 CRLF 全线误判为未格式化、CI 双平台真能跑绿的硬前提。
- CI 加固（M6 片1）：矩阵新增 per-OS `test-cmd`——ubuntu-latest 跑 `go test -race -cover ./...`、windows-latest 跑 `go test -cover ./...`（race 需 CGO + C 编译器，只在 Linux 开以免 Windows 无 gcc 误红）；build/vet/gofmt 双平台保持。
- `internal/ensureopen` 竖切全链集成测（M6 片1）：`fullFake` 补 `getNetlist` 分支后新增 `TestFullPipelineEnsureOpenToReserve`，一台假 CLI 同时喂 ensureOpen 完整仪式序列（session→ready→pages→activate）与 BOM 提取，串起「打开图纸 → 提取 BOM → 一键 Reserve」跨包接线，验分诊合计（6/4/2）、冻结只增 frozen 不动 stock、预约按激活页归组且 reserved、getNetlist 晚于 openDocument 的时序。全量 102 测绿（edacli 40 + ensureopen 30 + stock 14 + reserve 18）。
- README 复现章节（M6 片2）：把旧「快速开始」扩为评审照做即可的「复现指南」——前置与 EDA 定位三级优先（`LCEDA_PRO_PATH` → 常见安装路径自动探测 → PATH）、构建/`doctor` 自检与退出码约定（0/1/2）、无需真 EDA 的全量测试复现（`go test ./...` 102 用例 + 两条竖切旗舰测带预期输出）、真 EDA 读侧命令样例与预期结果（sessions/snapshot/summarize/netlist/invoke 逐条）、写侧 reserve 库 API 接线与 CI 徽章。命令/flag/输出均据 `cmd/edaforge` 实际实现与实跑回显核对，不虚构。
- `docs/acceptance.md` 目标验收表（M6 片3）：把赛事 V1–V19 验收项移植为公开仓验收表，逐行映射到仓内真实能力与具名 `go test` 用例作为证据，并按实做状态诚实标注：读侧 V1–V7 + 分诊/冻结 V8/V9 + CI V15 + 案例 V16 + 脱敏 V17 = ✅；实扣/红冲 V10/V11 = 🔧（mini 参照按总量记账，完整版 FIFO 格子/出入库流水/三账一致属仓外后端未纳入）；re-extract V12/迁移 V13/.eprj2 快照恢复 V14 = ⏳ 路线图；外部库 V18/自然语言改板 V19 = 🔬 加分未做。附 TC1–TC4 四个可运行案例（均为真实 `go test` 命令）。严格脱敏：只扫真凭据/私钥/私有路径且用字符类防 grep 命中本行自身（实测零命中），不引用任何外部开发仓名称/路径。README 补 `docs/acceptance.md` 直达链接。



### Fixed
- `.gitignore`：`eda-forge`/`edaforge` 加根锚定 `/`，不再误伤源码目录 `cmd/edaforge/`（此前导致 CLI 入口未入库）。

### 路线图（按里程碑小步移植，非一次性交付）
- 读侧：`snapshot` / `summarize`（进程内裁剪）/ `netlist` 下钻 / `bom.extract`。
- 仪式底座：`ensureOpen`（open → 轮询 ready → 图页激活）+ 就绪/加载坑兜底。
- 写侧：`schematic.reserve`（BOM→库存分诊→冻结→实扣→红冲）、`.eprj2` 快照/恢复、`sch.batchModify`（Source API 快路径 + canvas 兜底）。
- 库存参照：仓内 mini 领域模型 + SQLite（可换真后端）。
- 测试：假 CLI 桩，脱真 EDA 全量可测。
