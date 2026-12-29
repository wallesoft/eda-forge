#!/usr/bin/env bash
# eda-forge 一键端到端演示脚本（M7 · 评审照跑即可，可顺带录屏）
#
# 用法:
#   bash scripts/demo.sh                # 无真 EDA：只跑离线全量测试（假 CLI 桩）
#   bash scripts/demo.sh 你的工程.eprj2  # 连着真 EDA：在工程「副本」上实跑预览→写→复核→归档→恢复
#
# 纪律:
#   - 全程只操作传入工程的副本，绝不改动原件；
#   - 未连 EDA 时优雅降级，不硬崩、不造假；
#   - 演示用的 ops 位号（R1）若目标工程不存在，--dry-run 会如实标 MISS，不影响其余步骤。
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

PROJ="${1:-}"
BIN="./bin/edaforge"
TMP="$(mktemp -d)"
cleanup() { rm -rf "$TMP" 2>/dev/null || true; }
trap cleanup EXIT

# 编辑器刚启动（或刚升级）后首次 open 可能超出单次就绪等待而报 BRIDGE_NOT_READY，
# 实测重试一次即通；这里只对需要打开工程的调用做一轮预热重试。
run_open() {
  "$BIN" "$@" && return 0
  echo "   （首次未就绪，多为编辑器冷启动，预热重试一次…）"
  "$BIN" "$@"
}

echo "== 0. 构建 =="
mkdir -p bin
if ! go build -o "$BIN" ./cmd/edaforge; then
  echo "构建失败"; exit 1
fi
echo "build ok"

echo
echo "== 1. 全量测试（无需真 EDA，走假 CLI 桩，确定性可复现）=="
if ! go test ./... ; then
  echo "测试失败"; exit 1
fi
echo "tests ok"

echo
echo "== 2. 连接自检（edaforge doctor）=="
if ! "$BIN" doctor; then
  echo
  echo "-- 未连真 EDA：上面已完整演示离线测试。启动嘉立创EDA Pro（v4.1.70+）并打开任一工程后，"
  echo "   再运行: bash scripts/demo.sh <工程.eprj2>  即可演示真机读/写/归档全链路 --"
  exit 0
fi
echo "-- 已连真 EDA --"

if [ -z "$PROJ" ] || [ ! -f "$PROJ" ]; then
  echo
  echo "提示: 传入一个 .eprj2 工程路径以演示写侧 / 归档真机链路:"
  echo "      bash scripts/demo.sh /path/to/your.eprj2"
  echo "      （读侧 snapshot/summarize/netlist 需在编辑器里先打开该工程，再直接跑 $BIN snapshot 等）"
  exit 0
fi

COPY="$TMP/proj-copy.eprj2"
cp -f "$PROJ" "$COPY"   # 只在副本上演示，原件零改动

OPS="$TMP/ops.json"
printf '[{"designator":"R1","prop":"Value","newValue":"10k"},{"designator":"C1","prop":"Value","newValue":"100nF"}]' > "$OPS"

echo
echo "== 3. 写侧 --dry-run 只读预览（首跑即打开副本 + 读每器件现值，绝不写入）=="
run_open batch-modify --project "$COPY" --ops "$OPS" --dry-run

echo
echo "== 4. 写侧实际改属性（Source 快路径 + 同源回读 verified）=="
"$BIN" batch-modify --project "$COPY" --ops "$OPS"

echo
echo "== 5. 二次 --dry-run 复核（应全 SAME，证明写已落盘）=="
"$BIN" batch-modify --project "$COPY" --ops "$OPS" --dry-run

echo
echo "== 6. 归档快照 save + verify（附 SHA-256 完整性校验）=="
"$BIN" archive save --dest "$TMP" --label snap "$COPY"
SNAP="$(ls "$TMP"/proj-copy_snap_*.eprj2 2>/dev/null | head -1)"
[ -n "$SNAP" ] && "$BIN" archive verify "$SNAP"

echo
echo "== 7. 恢复到编辑器（archive restore → 官方 CLI open --path）=="
[ -n "$SNAP" ] && "$BIN" archive restore "$SNAP"

echo
echo "== 附: 读侧 snapshot（对编辑器当前已打开工程，best-effort，不影响演示成败）=="
"$BIN" snapshot || echo "   （snapshot 需编辑器已打开某工程；本演示读侧已由第 3 步 dry-run 覆盖）"

echo
echo "== 演示完成。副本与临时快照在 $TMP，脚本退出时自动清理；演示打开的会话如需回收见 README「复现指南」。=="
