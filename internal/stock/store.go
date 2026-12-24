// Package stock 是 eda-forge 的「mini 库存参照」——一套自足、可换真后端的最小库存/预约底座。
//
// 设计取舍：参赛仓严格保持纯 stdlib（见 go.mod 零 require），因此本包不绑定任何具体数据库驱动。
// 真正的换后端能力由 Store 接口承载：默认给一个纯 Go 内存实现（MemStore，可直接跑、可测、
// 零依赖），另给一个基于 database/sql 的实现（SQLStore）——集成方按需注册 SQLite 驱动
// （modernc.org/sqlite 或 mattn/go-sqlite3）即可落成真库，仓库本身不引第三方依赖。
// schema.go 里的建表 DDL 是这套参照的规范 schema，亦是对接真后端的契约。
//
// 冻结→实扣→红冲的状态机推进不在本底座内（属 M4 片4），这里只提供物料档案、库存三态口径与
// 预约行的持久化骨架，供上层引擎在其上编排。
package stock

import (
	"context"
	"errors"
)

// ErrInsufficientStock 表示可用库存不足以完成一次占用（stock−frozen < 需求）。状态机片会据此
// 整单回滚防超卖；底座先暴露该哨兵，供跨实现统一判定（errors.Is 可辨）。
var ErrInsufficientStock = errors.New("可用库存不足")

// ErrNotFound 表示按键查询未命中（配合 GetPart 的 bool 返回，亦可统一 errors.Is 判定）。
var ErrNotFound = errors.New("记录不存在")

// Part 是一个物料的最小库存档案。三态口径：Stock 总库存、Frozen 已冻结（被预约占用），
// 可用为派生值 Available() = Stock − Frozen（不为负）。分配到项目只增 Frozen、不动 Stock，
// 故「总量没变却领不走」= 可用被冻结吃掉，这是库存联动里最易踩的口径坑，集中在此纠正。
type Part struct {
	Ccode     string // 嘉立创 C 码；空串表示未编码物料（以位号/名称兜底建档）
	Name      string
	Footprint string
	Stock     int
	Frozen    int
}

// Available 返回可被新预约占用的净数量，下限夹到 0（防脏数据导致负可用）。
func (p Part) Available() int {
	if n := p.Stock - p.Frozen; n > 0 {
		return n
	}
	return 0
}

// ResState 是一条预约行的状态。生命周期：reserved（冻结占用）→ committed（实扣落库）
// 或 released（释放占用）；committed 后可 reversed（红冲回退到占用态）。底座仅定义词表与
// 持久化，推进规则在状态机片实现。
type ResState string

const (
	ResReserved  ResState = "reserved"  // 已冻结：占用可用库存，尚未出库
	ResCommitted ResState = "committed" // 已实扣：真正扣减总库存
	ResReleased  ResState = "released"  // 已释放：冻结占用回退（未实扣前撤销）
	ResReversed  ResState = "reversed"  // 已红冲：实扣的回退，库存回升
)

// Valid 报告状态是否在词表内（写入前护栏）。
func (s ResState) Valid() bool {
	switch s {
	case ResReserved, ResCommitted, ResReleased, ResReversed:
		return true
	}
	return false
}

// Reservation 是一条按「原理图」归组的占料行：某项目某张图对某 C 码需求 Qty。绑定单位是原理图
// （SchematicRef）而非项目——未归组的图挂系统兜底项目即可占料，这是本参照相对重量级 WMS 的精简处。
type Reservation struct {
	ID           int64
	ProjectID    int    // 0 = 未归组（上层可落兜底系统项目）
	SchematicRef string // 原理图标识（占料一等公民）
	Ccode        string
	Qty          int
	State        ResState
}

// Store 是库存参照的可换后端契约。所有写操作要求实现方保证单条原子（避免超卖/双记账的竞态由
// 上层状态机在其上组合）。ctx 预留超时/取消传播，便于真后端（网络数据库）接入。
type Store interface {
	// Migrate 建表（幂等：重复调用不报错）。
	Migrate(ctx context.Context) error
	// Close 释放底层资源（内存实现为 no-op）。
	Close() error

	// UpsertPart 按 Ccode 新增或整体覆盖一条物料档案。
	UpsertPart(ctx context.Context, p Part) error
	// GetPart 按 Ccode 取档案；第二个返回值为 false 表示不存在。
	GetPart(ctx context.Context, ccode string) (Part, bool, error)
	// ListParts 返回全部物料档案（按 Ccode 升序，稳定可复现）。
	ListParts(ctx context.Context) ([]Part, error)

	// AddReservation 追加一条占料行并回其自增 ID。
	AddReservation(ctx context.Context, r Reservation) (int64, error)
	// SetReservationState 按 ID 更新状态（非法状态返回错误）。
	SetReservationState(ctx context.Context, id int64, state ResState) error
	// GetReservation 按 ID 取一条预约；第二个返回值为 false 表示不存在（状态机据以校验当前态）。
	GetReservation(ctx context.Context, id int64) (Reservation, bool, error)
	// ListReservations 按原理图筛选（schematicRef 为空则返回全部）；按 ID 升序。
	ListReservations(ctx context.Context, schematicRef string) ([]Reservation, error)
}

// 编译期确认两种实现都满足契约。
var (
	_ Store = (*MemStore)(nil)
	_ Store = (*SQLStore)(nil)
)
