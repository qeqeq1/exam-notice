package keystore

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	"exam-notice/internal/config"
	"exam-notice/internal/sqlitedb"
)

// keysSchema 是凭据表。凭据总量很小，每次改动整表覆盖写，
// 与 JSON 文件的行为一致，不需要增量更新。ord 保留创建顺序。
const keysSchema = `
CREATE TABLE IF NOT EXISTS keys (
	id               TEXT PRIMARY KEY,
	secret           TEXT NOT NULL,
	admin            INTEGER NOT NULL DEFAULT 0,
	rate_per_min     INTEGER NOT NULL DEFAULT 120,
	burst            INTEGER NOT NULL DEFAULT 30,
	max_sids_per_min INTEGER NOT NULL DEFAULT 60,
	note             TEXT,
	ord              INTEGER NOT NULL DEFAULT 0
);`

// OpenSQLite 把凭据存进通知数据所在的那个库。
func OpenSQLite(dbPath string, seed []config.APIKey) (*Store, error) {
	db, err := sqlitedb.Open(dbPath)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(keysSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("建凭据表失败: %w", err)
	}
	return OpenWith(&dbStorage{db: db, path: dbPath}, seed)
}

// OpenWithFile 把 keys.json 里的凭据迁进库。库里已经有凭据时以库为准，
// keys.json 里没有可用内容时用 fallback 初始化，避免切换后端后一个凭据都没有。
func OpenWithFile(filePath, dbPath string, fallback []config.APIKey) (*Store, error) {
	var seed []config.APIKey
	raw, err := os.ReadFile(filePath)
	switch {
	case err == nil:
		var x file
		if err := json.Unmarshal(raw, &x); err != nil {
			return nil, fmt.Errorf("解析 %s 失败: %w", filePath, err)
		}
		seed = x.Keys
	case os.IsNotExist(err):
		// 没有文件就只打开库，不动已有凭据。
	default:
		return nil, err
	}
	if len(seed) == 0 {
		seed = fallback
	}
	return OpenSQLite(dbPath, seed)
}

// dbStorage 把凭据存成一张表。
type dbStorage struct {
	db   *sql.DB
	path string
}

func (d *dbStorage) Source() string { return d.path + " 的 keys 表" }

func (d *dbStorage) Close() error { return d.db.Close() }

func (d *dbStorage) Load() ([]config.APIKey, error) {
	rows, err := d.db.Query(`SELECT id, secret, admin, rate_per_min, burst,
			max_sids_per_min, coalesce(note,'')
		FROM keys ORDER BY ord, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []config.APIKey
	for rows.Next() {
		var k config.APIKey
		var admin int
		if err := rows.Scan(&k.ID, &k.Secret, &admin, &k.RatePerMin, &k.Burst,
			&k.MaxSIDsPerMin, &k.Note); err != nil {
			return nil, err
		}
		k.Admin = admin == 1
		out = append(out, k)
	}
	return out, rows.Err()
}

func (d *dbStorage) Save(keys []config.APIKey) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM keys"); err != nil {
		return err
	}
	ins, err := tx.Prepare(`INSERT INTO keys
		(id, secret, admin, rate_per_min, burst, max_sids_per_min, note, ord)
		VALUES (?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for i, k := range keys {
		if _, err := ins.Exec(k.ID, k.Secret, boolInt(k.Admin), k.RatePerMin, k.Burst,
			k.MaxSIDsPerMin, k.Note, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
