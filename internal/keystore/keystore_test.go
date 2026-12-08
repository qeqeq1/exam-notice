package keystore

import (
	"path/filepath"
	"testing"

	"exam-notice/internal/config"
)

func seed() []config.APIKey {
	return []config.APIKey{{
		ID: "local", Secret: "0123456789abcdef0123456789abcdef", Admin: true,
		RatePerMin: 600, Burst: 120, MaxSIDsPerMin: 300,
	}}
}

func TestOpenMigratesAndPersists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")

	s, err := Open(path, seed())
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}
	if got, ok := s.Get("local"); !ok || got.Secret == "" {
		t.Fatal("迁移后应能取到 local")
	}

	// 重新打开应读回同一份数据，说明已经落盘。
	s2, err := Open(path, nil)
	if err != nil {
		t.Fatalf("再次 Open 失败：%v", err)
	}
	if _, ok := s2.Get("local"); !ok {
		t.Fatal("重新打开后凭据丢失")
	}
}

func TestCreateValidates(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "keys.json"), seed())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Create(config.APIKey{ID: "带中文"}); err != ErrBadID {
		t.Fatalf("非法名称应返回 ErrBadID，得到 %v", err)
	}
	if _, err := s.Create(config.APIKey{ID: "ok", Secret: "short"}); err == nil {
		t.Fatal("过短的密钥应被拒绝")
	}

	k, err := s.Create(config.APIKey{ID: "app2", Note: "客户端"})
	if err != nil {
		t.Fatalf("新增失败：%v", err)
	}
	if len(k.Secret) != 64 {
		t.Fatalf("应生成 32 字节十六进制密钥，长度 %d", len(k.Secret))
	}
	if _, err := s.Create(config.APIKey{ID: "app2"}); err != ErrExists {
		t.Fatalf("重名应返回 ErrExists，得到 %v", err)
	}
}

func TestUpdateAndDefaults(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "keys.json"), seed())
	rate, sids := 30, 10
	note := "改过"
	k, err := s.Update("local", &rate, nil, &sids, &note)
	if err != nil {
		t.Fatalf("修改失败：%v", err)
	}
	if k.RatePerMin != 30 || k.MaxSIDsPerMin != 10 || k.Note != "改过" {
		t.Fatalf("修改结果不对：%+v", k)
	}
	if k.Burst != 120 {
		t.Fatalf("未指定的字段应保持不变，burst=%d", k.Burst)
	}
	if _, err := s.Update("不存在", &rate, nil, nil, nil); err != ErrNotFound {
		t.Fatalf("应返回 ErrNotFound，得到 %v", err)
	}
}

func TestDeleteProtectsLastAdmin(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "keys.json"), seed())

	if err := s.Delete("local"); err != ErrLastAdmin {
		t.Fatalf("删最后一个管理凭据应被拒绝，得到 %v", err)
	}
	// 加一个非管理凭据，再删管理凭据仍应被拒；加了管理凭据才允许删。
	if _, err := s.Create(config.APIKey{ID: "plain"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("local"); err != ErrLastAdmin {
		t.Fatalf("只有一个管理凭据时仍应拒绝，得到 %v", err)
	}
	if _, err := s.Create(config.APIKey{ID: "boss", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("local"); err != nil {
		t.Fatalf("有两个管理凭据时应允许删除：%v", err)
	}
	if _, ok := s.Get("local"); ok {
		t.Fatal("删除后不应再取到")
	}
	if err := s.Delete("local"); err != ErrNotFound {
		t.Fatalf("重复删除应返回 ErrNotFound，得到 %v", err)
	}
}

func TestRecordUsage(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "keys.json"), seed())
	s.Record("local", "ok", "/api/v1/meta")
	s.Record("local", "seat", "/api/v1/seat")
	s.Record("local", "seat", "/api/v1/seat")
	s.Record("local", "401", "/api/v1/seat")
	s.Record("local", "429", "/api/v1/seat")
	s.Record("nobody", "401", "/api/v1/seat")

	usage, unknown := s.Usage()
	u := usage["local"]
	if u.Requests != 1 || u.SeatQueries != 2 || u.Unauthorized != 1 || u.RateLimited != 1 {
		t.Fatalf("计数不对：%+v", u)
	}
	if u.LastPath != "/api/v1/seat" || u.LastSeenAt == "" {
		t.Fatalf("最近调用信息缺失：%+v", u)
	}
	if unknown != 1 {
		t.Fatalf("未知凭据计数应为 1，得到 %d", unknown)
	}
}
