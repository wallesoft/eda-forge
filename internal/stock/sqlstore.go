package stock

import (
	"context"
	"database/sql"
	"errors"
)

// SQLStore 是 Store 基于 database/sql 的实现：这是「接口抽象可换后端」的真库那一端。
// 关键点是——database/sql 是标准库，本包不 import 任何具体驱动；集成方在自己代码里 blank-import
// 一个 SQLite 驱动（modernc.org/sqlite 纯 Go，或 mattn/go-sqlite3 需 CGO），把打开好的 *sql.DB
// 交给 NewSQLStore 即可落成真库。这样参赛仓保持零第三方依赖，同时给出可直接对接 SQLite 的实现。
//
// 占料原子性：本层用单条 UPSERT / 条件 UPDATE 表达，跨行的「冻结→实扣→红冲」事务编排在状态机片
// 经由 *sql.DB 的 Tx 组合（见 SQLStore.DB）。
type SQLStore struct {
	db *sql.DB
}

// NewSQLStore 包装一个已打开的 *sql.DB（驱动名由调用方 sql.Open 时决定）。
func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }

// DB 暴露底层连接，供上层开启事务做跨行原子编排（状态机片用）。
func (s *SQLStore) DB() *sql.DB { return s.db }

// Migrate 逐条执行规范 DDL 建表（IF NOT EXISTS，幂等）。
func (s *SQLStore) Migrate(ctx context.Context) error {
	for _, stmt := range schemaStatements {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// Close 关闭底层连接。
func (s *SQLStore) Close() error { return s.db.Close() }

// UpsertPart 以 SQLite 原生 UPSERT（ON CONFLICT DO UPDATE）按 Ccode 整体覆盖。
func (s *SQLStore) UpsertPart(ctx context.Context, p Part) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO parts (ccode, name, footprint, stock, frozen)
         VALUES (?, ?, ?, ?, ?)
         ON CONFLICT(ccode) DO UPDATE SET
           name=excluded.name, footprint=excluded.footprint,
           stock=excluded.stock, frozen=excluded.frozen`,
		p.Ccode, p.Name, p.Footprint, p.Stock, p.Frozen)
	return err
}

// GetPart 按 Ccode 取档案；无行返回 (Part,false,nil)。
func (s *SQLStore) GetPart(ctx context.Context, ccode string) (Part, bool, error) {
	var p Part
	err := s.db.QueryRowContext(ctx,
		`SELECT ccode, name, footprint, stock, frozen FROM parts WHERE ccode = ?`, ccode).
		Scan(&p.Ccode, &p.Name, &p.Footprint, &p.Stock, &p.Frozen)
	if errors.Is(err, sql.ErrNoRows) {
		return Part{}, false, nil
	}
	if err != nil {
		return Part{}, false, err
	}
	return p, true, nil
}

// ListParts 返回全部档案，按 Ccode 升序。
func (s *SQLStore) ListParts(ctx context.Context) ([]Part, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ccode, name, footprint, stock, frozen FROM parts ORDER BY ccode`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Part
	for rows.Next() {
		var p Part
		if err := rows.Scan(&p.Ccode, &p.Name, &p.Footprint, &p.Stock, &p.Frozen); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddReservation 追加占料行（空状态补 reserved），回自增 ID。
func (s *SQLStore) AddReservation(ctx context.Context, r Reservation) (int64, error) {
	state := r.State
	if state == "" {
		state = ResReserved
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO reservations (project_id, schematic_ref, ccode, qty, state) VALUES (?, ?, ?, ?, ?)`,
		r.ProjectID, r.SchematicRef, r.Ccode, r.Qty, string(state))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetReservationState 按 ID 更新状态；非法状态拒绝，未命中返回 ErrNotFound。
func (s *SQLStore) SetReservationState(ctx context.Context, id int64, state ResState) error {
	if !state.Valid() {
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `UPDATE reservations SET state = ? WHERE id = ?`, string(state), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetReservation 按 ID 取一条预约；无行返回 (Reservation,false,nil)。
func (s *SQLStore) GetReservation(ctx context.Context, id int64) (Reservation, bool, error) {
	var (
		r     Reservation
		state string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, schematic_ref, ccode, qty, state FROM reservations WHERE id = ?`, id).
		Scan(&r.ID, &r.ProjectID, &r.SchematicRef, &r.Ccode, &r.Qty, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return Reservation{}, false, nil
	}
	if err != nil {
		return Reservation{}, false, err
	}
	r.State = ResState(state)
	return r, true, nil
}

// ListReservations 按原理图筛选（空=全部），按 ID 升序。
func (s *SQLStore) ListReservations(ctx context.Context, schematicRef string) ([]Reservation, error) {
	q := `SELECT id, project_id, schematic_ref, ccode, qty, state FROM reservations`
	var args []any
	if schematicRef != "" {
		q += ` WHERE schematic_ref = ?`
		args = append(args, schematicRef)
	}
	q += ` ORDER BY id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reservation
	for rows.Next() {
		var (
			r     Reservation
			state string
		)
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.SchematicRef, &r.Ccode, &r.Qty, &state); err != nil {
			return nil, err
		}
		r.State = ResState(state)
		out = append(out, r)
	}
	return out, rows.Err()
}
