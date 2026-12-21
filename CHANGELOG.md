# Changelog

本项目所有值得注意的变更都会记录在此文件。
格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### Added
- 立项骨架：仓库结构、README、Apache-2.0 许可、CI（Linux + Windows）占位。
- `cmd/edaforge`：自跑 CLI 入口（当前为 usage 占位，后续移植 edacli 定位 + doctor + invoke）。

### 路线图（按里程碑小步移植，非一次性交付）
- 读侧：`snapshot` / `summarize`（进程内裁剪）/ `netlist` 下钻 / `bom.extract`。
- 仪式底座：`ensureOpen`（open → 轮询 ready → 图页激活）+ 就绪/加载坑兜底。
- 写侧：`schematic.reserve`（BOM→库存分诊→冻结→实扣→红冲）、`.eprj2` 快照/恢复、`sch.batchModify`（Source API 快路径 + canvas 兜底）。
- 库存参照：仓内 mini 领域模型 + SQLite（可换真后端）。
- 测试：假 CLI 桩，脱真 EDA 全量可测。
