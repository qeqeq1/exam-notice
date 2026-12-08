// Package sqlitedb 统一 SQLite 的打开方式。
//
// 三个 pragma 缺一不可：busy_timeout 让并发写排队等待而不是立刻报锁；
// journal_mode 取 WAL，读不阻塞写；synchronous 取 NORMAL，在 WAL 下提交
// 的事务不会因为进程退出丢失，只有掉电可能丢最后几条。
package sqlitedb

import (
	"database/sql"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Open 打开数据库文件，目录不存在时创建。
func Open(path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// 单进程读写，连接数给小一点，避免每个连接各占一份页缓存。
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	return db, nil
}
