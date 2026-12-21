# eda-forge

> 用嘉立创EDA（JLCEDA / EasyEDA）专业版**官方 CLI** 驱动桌面端的自动化插件 / 命令行工具，打通「设计现场 ↔ 物料台账」。
> 赛道：工具生态（插件 / CLI / SDK / 脚本）

**统一参赛话题：#嘉立创EDA AI生态热身赛**

## 它能做什么（30 秒）
- **读**：工程快照 / 原理图摘要 / 网表下钻 / BOM 提取（进程内裁剪，真板不炸 token）
- **写**：画完图一键把 BOM 落成库存预约（分诊 existing/purchase → 冻结 → 实扣 → 红冲）
- **存**：`.eprj2` 快照归档 / CLI 一条命令恢复到编辑器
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

## 快速开始（复现）
- 前置：嘉立创EDA 专业版 v4.1.70+（推荐 4.1.118+）；Go 1.25+
- 构建：`go build ./...`
- 测试：`go test ./...`（假 CLI 桩，无需真 EDA）
- CLI：`go run ./cmd/edaforge`

## 能力清单（稳定 / 🔬实验性）
- 稳定只读：`project.snapshot`、`sch.summarize`、`sch.netlist`、`bom.extract`、`project.path`、`doc`。
- 稳定写侧：`schematic.reserve`、`project.saveSnapshot` / `restore`。
- 🔬实验性（opt-in）：`sch.batchModify`、`lib.upsert`、`pcb.probe/drc`。

## 路线图 / 边界 / 许可
- 路线图见 `CHANGELOG.md` 与 `docs/`。
- 边界：危险/写命令面须用户明示；库存侧开源版为仓内精简参照，生产可换真后端。
- License：Apache-2.0（见 `LICENSE`）。

---

**参赛话题（完整保留）：#嘉立创EDA AI生态热身赛**
