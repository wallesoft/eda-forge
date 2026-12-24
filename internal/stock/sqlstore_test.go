package stock

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

// 用一个记录/脚本型的假 database/sql 驱动（纯标准库），在不引入真实 SQLite 驱动的前提下验证：
// SQLStore 确实把规范 DDL 与参数化语句下发给后端（建表可跑），且扫描接线正确。真 SQLite 驱动的
// 端到端行为在 M4 片5 集成里补。

type stmtRec struct {
	query string
	args  []driver.Value
}

type fake struct {
	mu       sync.Mutex
	execs    []stmtRec
	queries  []stmtRec
	lastID   int64
	affected int64
	rowsFor  func(query string) (cols []string, data [][]driver.Value)
}

var current *fake

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{}, nil }

type fakeConn struct{}

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("fake: no tx") }

func (c *fakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	f := current
	f.mu.Lock()
	f.execs = append(f.execs, stmtRec{query: query, args: namedToValues(args)})
	f.lastID++
	id, aff := f.lastID, f.affected
	f.mu.Unlock()
	return fakeResult{lastInsertID: id, rowsAffected: aff}, nil
}

func (c *fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	f := current
	f.mu.Lock()
	f.queries = append(f.queries, stmtRec{query: query, args: namedToValues(args)})
	fn := f.rowsFor
	f.mu.Unlock()
	var cols []string
	var data [][]driver.Value
	if fn != nil {
		cols, data = fn(query)
	}
	return &fakeRows{cols: cols, data: data}, nil
}

func namedToValues(args []driver.NamedValue) []driver.Value {
	out := make([]driver.Value, len(args))
	for i, a := range args {
		out[i] = a.Value
	}
	return out
}

type fakeResult struct{ lastInsertID, rowsAffected int64 }

func (r fakeResult) LastInsertId() (int64, error) { return r.lastInsertID, nil }
func (r fakeResult) RowsAffected() (int64, error) { return r.rowsAffected, nil }

type fakeRows struct {
	cols []string
	data [][]driver.Value
	i    int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.i >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.i])
	r.i++
	return nil
}

var registerOnce sync.Once

func newFakeDB(t *testing.T) *sql.DB {
	t.Helper()
	registerOnce.Do(func() { sql.Register("stocktest", fakeDriver{}) })
	current = &fake{affected: 1}
	db, err := sql.Open("stocktest", "mem")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSQLStoreMigrateIssuesDDL(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(current.execs) != len(schemaStatements) {
		t.Fatalf("应下发 %d 条建表语句, got=%d", len(schemaStatements), len(current.execs))
	}
	if !strings.Contains(current.execs[0].query, "CREATE TABLE IF NOT EXISTS parts") {
		t.Errorf("首条应建 parts 表: %s", current.execs[0].query)
	}
	if !strings.Contains(current.execs[1].query, "CREATE TABLE IF NOT EXISTS reservations") {
		t.Errorf("次条应建 reservations 表: %s", current.execs[1].query)
	}
	if !strings.Contains(current.execs[2].query, "CREATE INDEX IF NOT EXISTS") {
		t.Errorf("末条应建索引: %s", current.execs[2].query)
	}
}

func TestSQLStoreUpsertParams(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	if err := s.UpsertPart(context.Background(), Part{Ccode: "C1", Name: "R", Footprint: "0402", Stock: 10, Frozen: 3}); err != nil {
		t.Fatal(err)
	}
	e := current.execs[0]
	if !strings.Contains(e.query, "INSERT INTO parts") || !strings.Contains(e.query, "ON CONFLICT(ccode)") {
		t.Errorf("应为 parts 的 UPSERT: %s", e.query)
	}
	want := []driver.Value{"C1", "R", "0402", int64(10), int64(3)}
	if len(e.args) != len(want) {
		t.Fatalf("参数个数错: got=%d", len(e.args))
	}
	for i := range want {
		if e.args[i] != want[i] {
			t.Errorf("参数[%d]=%v want %v", i, e.args[i], want[i])
		}
	}
}

func TestSQLStoreGetPartScansRow(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	current.rowsFor = func(string) ([]string, [][]driver.Value) {
		return []string{"ccode", "name", "footprint", "stock", "frozen"},
			[][]driver.Value{{"C1", "R", "0402", int64(10), int64(3)}}
	}
	p, ok, err := s.GetPart(context.Background(), "C1")
	if err != nil || !ok {
		t.Fatalf("应命中: ok=%v err=%v", ok, err)
	}
	if p.Ccode != "C1" || p.Name != "R" || p.Stock != 10 || p.Frozen != 3 {
		t.Errorf("扫描错: %+v", p)
	}
	q := current.queries[0]
	if !strings.Contains(q.query, "FROM parts WHERE ccode") {
		t.Errorf("查询语句错: %s", q.query)
	}
	if q.args[0] != driver.Value("C1") {
		t.Errorf("查询参数应为 ccode, got=%v", q.args[0])
	}
}

func TestSQLStoreGetPartNotFound(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	current.rowsFor = func(string) ([]string, [][]driver.Value) {
		return []string{"ccode", "name", "footprint", "stock", "frozen"}, nil
	}
	_, ok, err := s.GetPart(context.Background(), "Z")
	if ok || err != nil {
		t.Errorf("无行应 (false,nil), ok=%v err=%v", ok, err)
	}
}

func TestSQLStoreAddReservationReturnsID(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	id, err := s.AddReservation(context.Background(), Reservation{ProjectID: 7, SchematicRef: "schA", Ccode: "C1", Qty: 2})
	if err != nil {
		t.Fatal(err)
	}
	if id != 1 {
		t.Errorf("应回自增 ID=1, got=%d", id)
	}
	e := current.execs[0]
	if !strings.Contains(e.query, "INSERT INTO reservations") {
		t.Errorf("应插 reservations: %s", e.query)
	}
	// 空状态补默认 reserved
	if e.args[4] != driver.Value("reserved") {
		t.Errorf("默认状态应 reserved, got=%v", e.args[4])
	}
}

func TestSQLStoreSetReservationState(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	if err := s.SetReservationState(context.Background(), 5, ResCommitted); err != nil {
		t.Fatal(err)
	}
	e := current.execs[0]
	if !strings.Contains(e.query, "UPDATE reservations SET state") {
		t.Errorf("应改 reservations.state: %s", e.query)
	}
	if e.args[0] != driver.Value("committed") || e.args[1] != driver.Value(int64(5)) {
		t.Errorf("改态参数错: %v", e.args)
	}
	// RowsAffected==0 → ErrNotFound
	current.affected = 0
	if err := s.SetReservationState(context.Background(), 999, ResReleased); !errors.Is(err, ErrNotFound) {
		t.Errorf("未命中应 ErrNotFound, got=%v", err)
	}
	// 非法状态在执行前即拒
	if err := s.SetReservationState(context.Background(), 1, ResState("bogus")); !errors.Is(err, ErrNotFound) {
		t.Errorf("非法状态应拒, got=%v", err)
	}
}

func TestSQLStoreGetReservationScansRow(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	current.rowsFor = func(string) ([]string, [][]driver.Value) {
		return []string{"id", "project_id", "schematic_ref", "ccode", "qty", "state"},
			[][]driver.Value{{int64(5), int64(7), "schA", "C1", int64(2), "reserved"}}
	}
	r, ok, err := s.GetReservation(context.Background(), 5)
	if err != nil || !ok {
		t.Fatalf("应命中: ok=%v err=%v", ok, err)
	}
	if r.ID != 5 || r.ProjectID != 7 || r.SchematicRef != "schA" || r.Ccode != "C1" || r.Qty != 2 || r.State != ResReserved {
		t.Errorf("扫描错: %+v", r)
	}
	q := current.queries[0]
	if !strings.Contains(q.query, "FROM reservations WHERE id") {
		t.Errorf("查询语句错: %s", q.query)
	}
	if q.args[0] != driver.Value(int64(5)) {
		t.Errorf("查询参数应为 id, got=%v", q.args[0])
	}
}

func TestSQLStoreGetReservationNotFound(t *testing.T) {
	s := NewSQLStore(newFakeDB(t))
	defer s.Close()
	current.rowsFor = func(string) ([]string, [][]driver.Value) {
		return []string{"id", "project_id", "schematic_ref", "ccode", "qty", "state"}, nil
	}
	_, ok, err := s.GetReservation(context.Background(), 999)
	if ok || err != nil {
		t.Errorf("无行应 (false,nil), ok=%v err=%v", ok, err)
	}
}
