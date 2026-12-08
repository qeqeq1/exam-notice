package httpapi

import (
	"path/filepath"
	"testing"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/keystore"
)

func testAuth(t *testing.T) (*Authenticator, *keystore.Store) {
	t.Helper()
	ks, err := keystore.Open(filepath.Join(t.TempDir(), "keys.json"), []config.APIKey{{
		ID: "admin", Secret: "0123456789abcdef0123456789abcdef", Admin: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return NewAuthenticator(ks), ks
}

func TestTokenRoundTrip(t *testing.T) {
	a, ks := testAuth(t)
	k, _ := ks.Get("admin")

	tok, exp := a.issueToken(k)
	if !exp.After(time.Now()) {
		t.Fatalf("过期时间应晚于当前：%v", exp)
	}
	got, err := a.verifyToken(tok)
	if err != nil {
		t.Fatalf("校验失败：%v", err)
	}
	if got.ID != "admin" || !got.Admin {
		t.Fatalf("取回的凭据不对：%+v", got)
	}
}

func TestTokenRejected(t *testing.T) {
	a, ks := testAuth(t)
	k, _ := ks.Get("admin")
	tok, _ := a.issueToken(k)

	cases := map[string]string{
		"改签名": tok[:len(tok)-2] + "00",
		"空串":  "",
		"少一段": tok[:len(tok)-5],
	}
	for name, bad := range cases {
		if _, err := a.verifyToken(bad); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}

	// 过期令牌
	old := a.now
	a.now = func() time.Time { return old().Add(9 * time.Hour) }
	defer func() { a.now = old }()
	if _, err := a.verifyToken(tok); err != ErrSessionExpired {
		t.Fatalf("过期令牌应返回 ErrSessionExpired，得到 %v", err)
	}
}

func TestTokenDiesWithKey(t *testing.T) {
	a, ks := testAuth(t)
	k, _ := ks.Get("admin")
	tok, _ := a.issueToken(k)

	// 必须留一个管理凭据才能删，所以先补一个。
	if _, err := ks.Create(config.APIKey{ID: "boss", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := ks.Delete("admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.verifyToken(tok); err != ErrSessionBad {
		t.Fatalf("凭据吊销后令牌应失效，得到 %v", err)
	}
}

func TestLoginLimiter(t *testing.T) {
	l := newLoginLimiter()
	now := time.Now()
	for i := 0; i < loginBurst; i++ {
		if !l.allow("admin", now) {
			t.Fatalf("第 %d 次应仍允许", i+1)
		}
		l.fail("admin", now)
	}
	if l.allow("admin", now) {
		t.Fatal("超过失败上限后应拒绝")
	}
	// 换一个凭据名不受影响
	if !l.allow("other", now) {
		t.Fatal("其他凭据名不应被连带锁定")
	}
	// 窗口过后恢复
	if !l.allow("admin", now.Add(loginWindow+time.Second)) {
		t.Fatal("窗口过后应恢复")
	}
	l.reset("admin")
	if !l.allow("admin", now) {
		t.Fatal("reset 后应允许")
	}
}
