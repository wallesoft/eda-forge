package stock

import (
	"context"
	"sort"
	"sync"
)

// MemStore 是 Store 的纯 Go 内存实现：参赛仓默认参照、单元测试基线，也是「接口抽象可换后端」
// 里开箱即跑的那一端。加锁保证并发安全（读用 RLock、写用 Lock），ID 用单调自增计数器模拟 AUTOINCREMENT。
// 进程重启即清空——真持久化交给 SQLStore 换后端，或把 MemStore 当作缓存/测试替身。
type MemStore struct {
	mu           sync.RWMutex
	parts        map[string]Part
	reservations []Reservation
	nextID       int64
}

// NewMemStore 构造一个空的内存储存。
func NewMemStore() *MemStore {
	return &MemStore{parts: make(map[string]Part)}
}

// Migrate 对内存实现是 no-op（建表概念不适用，保留以满足契约、幂等）。
func (m *MemStore) Migrate(_ context.Context) error { return nil }

// Close 对内存实现是 no-op。
func (m *MemStore) Close() error { return nil }

// UpsertPart 按 Ccode 整体覆盖（存在即替换）。
func (m *MemStore) UpsertPart(_ context.Context, p Part) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.parts[p.Ccode] = p
	return nil
}

// GetPart 按 Ccode 取档案。
func (m *MemStore) GetPart(_ context.Context, ccode string) (Part, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.parts[ccode]
	return p, ok, nil
}

// ListParts 返回全部档案，按 Ccode 升序（稳定可复现，不暴露 map 随机序）。
func (m *MemStore) ListParts(_ context.Context) ([]Part, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Part, 0, len(m.parts))
	for _, p := range m.parts {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ccode < out[j].Ccode })
	return out, nil
}

// AddReservation 追加一条占料行并返回自增 ID（空状态默认 reserved）。
func (m *MemStore) AddReservation(_ context.Context, r Reservation) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.State == "" {
		r.State = ResReserved
	}
	m.nextID++
	r.ID = m.nextID
	m.reservations = append(m.reservations, r)
	return r.ID, nil
}

// SetReservationState 按 ID 更新状态；非法状态拒绝，未命中返回 ErrNotFound。
func (m *MemStore) SetReservationState(_ context.Context, id int64, state ResState) error {
	if !state.Valid() {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.reservations {
		if m.reservations[i].ID == id {
			m.reservations[i].State = state
			return nil
		}
	}
	return ErrNotFound
}

// GetReservation 按 ID 线性查找预约（内存参照规模小，直接扫描；返回副本）。
func (m *MemStore) GetReservation(_ context.Context, id int64) (Reservation, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.reservations {
		if r.ID == id {
			return r, true, nil
		}
	}
	return Reservation{}, false, nil
}

// ListReservations 按原理图筛选（空=全部），按 ID 升序返回副本（防外部改内部切片）。
func (m *MemStore) ListReservations(_ context.Context, schematicRef string) ([]Reservation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Reservation, 0, len(m.reservations))
	for _, r := range m.reservations {
		if schematicRef == "" || r.SchematicRef == schematicRef {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
