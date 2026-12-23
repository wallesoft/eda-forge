package stock

// 规范 schema：这是本参照的数据模型契约，也是对接真后端时的建表依据。刻意只用 SQLite 普遍
// 支持的类型与语法（INTEGER PRIMARY KEY AUTOINCREMENT / TEXT / CREATE INDEX IF NOT EXISTS），
// 便于 modernc.org/sqlite 与 mattn/go-sqlite3 都能直接跑。Migrate 逐条幂等执行。
const (
	TableParts        = "parts"
	TableReservations = "reservations"
)

// schemaStatements 按顺序执行，全部带 IF NOT EXISTS，重复 Migrate 安全。
var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS parts (
    ccode     TEXT PRIMARY KEY,
    name      TEXT NOT NULL DEFAULT '',
    footprint TEXT NOT NULL DEFAULT '',
    stock     INTEGER NOT NULL DEFAULT 0,
    frozen    INTEGER NOT NULL DEFAULT 0
)`,
	`CREATE TABLE IF NOT EXISTS reservations (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id    INTEGER NOT NULL DEFAULT 0,
    schematic_ref TEXT NOT NULL DEFAULT '',
    ccode         TEXT NOT NULL DEFAULT '',
    qty           INTEGER NOT NULL DEFAULT 0,
    state         TEXT NOT NULL DEFAULT 'reserved'
)`,
	`CREATE INDEX IF NOT EXISTS idx_reservations_schematic ON reservations (schematic_ref)`,
}
