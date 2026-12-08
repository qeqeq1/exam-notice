package keystore

import (
	"path/filepath"
	"testing"

	"exam-notice/internal/config"
)

// TestSQLiteStorageMatchesFile 两种落盘方式对同一串操作必须给出一致结果。
func TestSQLiteStorageMatchesFile(t *testing.T) {
	dir := t.TempDir()
	mem, err := Open(filepath.Join(dir, "keys.json"), seed())
	if err != nil {
		t.Fatalf("打开 JSON 凭据失败：%v", err)
	}
	dbPath := filepath.Join(dir, "examd.db")
	sq, err := OpenSQLite(dbPath, seed())
	if err != nil {
		t.Fatalf("打开 SQLite 凭据失败：%v", err)
	}
	t.Cleanup(func() { sq.Close() })

	ops := func(s *Store) {
		if _, err := s.Create(config.APIKey{ID: "app2", Secret: "abcdef0123456789abcdef", Note: "客户端"}); err != nil {
			t.Fatalf("新增失败：%v", err)
		}
		if _, err := s.Create(config.APIKey{ID: "boss", Admin: true}); err != nil {
			t.Fatalf("新增管理凭据失败：%v", err)
		}
		rate, sids, note := 30, 10, "改过"
		if _, err := s.Update("app2", &rate, nil, &sids, &note); err != nil {
			t.Fatalf("修改失败：%v", err)
		}
		if err := s.Delete("app2"); err != nil {
			t.Fatalf("删除失败：%v", err)
		}
	}
	ops(mem)
	ops(sq)

	a, b := mem.List(), sq.List()
	if len(a) != len(b) {
		t.Fatalf("凭据条数不同：JSON %d，SQLite %d", len(a), len(b))
	}
	for i := range a {
		// 两次 Create 各自随机生成密钥，逐字段比到密钥以外即可，另有 localStorage 用例覆盖密钥落盘。
		if a[i].ID != b[i].ID || a[i].Admin != b[i].Admin || a[i].Note != b[i].Note ||
			a[i].RatePerMin != b[i].RatePerMin || a[i].Burst != b[i].Burst ||
			a[i].MaxSIDsPerMin != b[i].MaxSIDsPerMin {
			t.Fatalf("第 %d 条凭据不同\nJSON   %+v\nSQLite %+v", i, a[i], b[i])
		}
	}
}

// TestSQLiteStoragePersists 关掉再打开要读回同一份数据。
func TestSQLiteStoragePersists(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "examd.db")
	s, err := OpenSQLite(dbPath, seed())
	if err != nil {
		t.Fatalf("打开失败：%v", err)
	}
	created, err := s.Create(config.APIKey{ID: "app2", Note: "客户端"})
	if err != nil {
		t.Fatalf("新增失败：%v", err)
	}
	s.Close()

	s2, err := OpenSQLite(dbPath, nil)
	if err != nil {
		t.Fatalf("再次打开失败：%v", err)
	}
	defer s2.Close()
	got, ok := s2.Get("app2")
	if !ok {
		t.Fatal("重新打开后凭据丢失")
	}
	if got.Secret != created.Secret || got.Note != "客户端" {
		t.Fatalf("读回的凭据不对：%+v", got)
	}
	// seed 为空时不应因为读不到数据而把原有凭据覆盖掉。
	if _, ok := s2.Get("local"); !ok {
		t.Fatal("原有凭据被覆盖")
	}
	if got, want := len(s2.List()), 2; got != want {
		t.Fatalf("凭据条数应为 %d，实际 %d", want, got)
	}
}

// TestSQLiteOrderStable 列表顺序按创建顺序，不受主键排序影响。
func TestSQLiteOrderStable(t *testing.T) {
	s, err := OpenSQLite(filepath.Join(t.TempDir(), "examd.db"), seed())
	if err != nil {
		t.Fatalf("打开失败：%v", err)
	}
	defer s.Close()
	for _, id := range []string{"aaa", "zzz", "mmm"} {
		if _, err := s.Create(config.APIKey{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, k := range s.List() {
		ids = append(ids, k.ID)
	}
	want := []string{"local", "aaa", "zzz", "mmm"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("顺序不对：%v", ids)
		}
	}
}

// 从 json 后端切到 sqlite 时，keys.json 里那份凭据要迁进库；
// 没有 keys.json 时才退回 config.json 里的初始凭据，不能出现一个凭据都没有的库。
func TestOpenWithFileMigratesThenFallsBack(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "keys.json")
	dbPath := filepath.Join(dir, "examd.db")

	// 先把 keys.json 写成一份「切换前手工改过」的内容。
	old, err := Open(filePath, seed())
	if err != nil {
		t.Fatalf("写 keys.json 失败：%v", err)
	}
	if _, err := old.Create(config.APIKey{ID: "app1", Secret: "abcdef0123456789abcdef", Note: "外部调用"}); err != nil {
		t.Fatalf("新增失败：%v", err)
	}

	db, err := OpenWithFile(filePath, dbPath, seed())
	if err != nil {
		t.Fatalf("迁移失败：%v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, ok := db.Get("app1"); !ok {
		t.Error("keys.json 里的 app1 没有迁进库")
	}
	if len(db.List()) != 2 {
		t.Errorf("库里凭据数 %d，期望 2", len(db.List()))
	}

	// 换一个空目录，keys.json 不存在时用 fallback。
	dir2 := t.TempDir()
	db2, err := OpenWithFile(filepath.Join(dir2, "keys.json"), filepath.Join(dir2, "examd.db"), seed())
	if err != nil {
		t.Fatalf("打开失败：%v", err)
	}
	t.Cleanup(func() { db2.Close() })
	if _, ok := db2.Get("local"); !ok {
		t.Error("没有 keys.json 时应使用传入的兜底凭据")
	}
}
