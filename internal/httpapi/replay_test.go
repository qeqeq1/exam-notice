package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/keystore"
)

const testSecret = "0123456789abcdef0123456789abcdef"

// newTestServer 造一个只装了凭据与验证器的服务，够 secure 中间件用。
func newTestServer(t *testing.T) (*Server, config.APIKey) {
	t.Helper()
	ks, err := keystore.Open(filepath.Join(t.TempDir(), "keys.json"), []config.APIKey{{
		ID: "app", Secret: testSecret, RatePerMin: 6000, Burst: 600, MaxSIDsPerMin: 600,
	}})
	if err != nil {
		t.Fatal(err)
	}
	k, ok := ks.Get("app")
	if !ok {
		t.Fatal("凭据没写进库")
	}
	s := &Server{ks: ks, auth: NewAuthenticator(ks)}
	return s, k
}

// signed 造一个签名正确的请求。nonce 由调用方给定，重复投递时用同一个值。
func signed(t *testing.T, k config.APIKey, method, target, nonce string) *http.Request {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatalf("路径不合法：%v", err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	r := httptest.NewRequest(method, target, nil)
	r.Header.Set(HeaderKeyID, k.ID)
	r.Header.Set(HeaderTime, ts)
	r.Header.Set(HeaderNonce, nonce)
	r.Header.Set(HeaderSign, Sign(k.Secret, Canonical(method, u.Path, u.RawQuery, ts, nonce)))
	return r
}

// 重复投递同一个请求时，应当拿到与首次完全一致的响应，而不是 401。
func TestReplayServesFirstResponse(t *testing.T) {
	s, k := newTestServer(t)
	var calls int32
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		writeJSON(w, http.StatusOK, map[string]any{"sid": r.URL.Query().Get("sid")})
	})

	first := httptest.NewRecorder()
	h.ServeHTTP(first, signed(t, k, "GET", "/api/v1/seat?sid=202401010001", "nonce-a"))
	if first.Code != http.StatusOK {
		t.Fatalf("首次请求应为 200，得到 %d：%s", first.Code, first.Body.String())
	}

	again := httptest.NewRecorder()
	h.ServeHTTP(again, signed(t, k, "GET", "/api/v1/seat?sid=202401010001", "nonce-a"))
	if again.Code != first.Code {
		t.Fatalf("重放状态码应与首次一致：%d 与 %d", again.Code, first.Code)
	}
	if again.Body.String() != first.Body.String() {
		t.Fatalf("重放响应体应与首次一致：%q 与 %q", again.Body.String(), first.Body.String())
	}
	if got := again.Header().Get("X-Replay"); got != "1" {
		t.Fatalf("重放应带 X-Replay: 1，得到 %q", got)
	}
	if got := again.Header().Get("Content-Type"); got != first.Header().Get("Content-Type") {
		t.Fatalf("重放应保留首次的响应头，Content-Type 为 %q", got)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("重放不应重新执行处理逻辑，实际执行 %d 次", n)
	}
}

// 首次请求还没写完响应就来了重复投递，应当等它写完再回放。
func TestReplayWaitsForInflight(t *testing.T) {
	s, k := newTestServer(t)
	started := make(chan struct{})
	release := make(chan struct{})
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		writeJSON(w, http.StatusOK, map[string]any{"slow": true})
	})

	go h.ServeHTTP(httptest.NewRecorder(), signed(t, k, "GET", "/api/v1/meta", "nonce-b"))
	<-started

	got := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, signed(t, k, "GET", "/api/v1/meta", "nonce-b"))
		got <- rec
	}()

	// 首次被放行之前，重放请求不应该提前返回。
	select {
	case rec := <-got:
		t.Fatalf("首次请求未完成时重放不该返回，得到 %d", rec.Code)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)

	select {
	case rec := <-got:
		if rec.Code != http.StatusOK {
			t.Fatalf("首次完成之后重放应回放 200，得到 %d：%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Replay") != "1" {
			t.Fatal("重放应带 X-Replay: 1")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("首次请求完成后重放仍未返回")
	}
}

// 处理逻辑崩了，不能把半截响应留给重放。
func TestReplayAfterPanicNotCached(t *testing.T) {
	s, k := newTestServer(t)
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) { panic("boom") })

	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), signed(t, k, "GET", "/api/v1/meta", "nonce-c"))
	}()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signed(t, k, "GET", "/api/v1/meta", "nonce-c"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("没有可回放的响应时应回 409，得到 %d：%s", rec.Code, rec.Body.String())
	}
}

// 响应体超过上限时不缓存，重放方被要求换随机串，而不是拿到截断的内容。
func TestReplaySkippedWhenTooLarge(t *testing.T) {
	s, k := newTestServer(t)
	big := make([]byte, maxSnapBody+1)
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(big) })

	first := httptest.NewRecorder()
	h.ServeHTTP(first, signed(t, k, "GET", "/api/v1/files/k", "nonce-d"))
	if first.Body.Len() != len(big) {
		t.Fatalf("首次响应应完整写出，实际 %d 字节", first.Body.Len())
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signed(t, k, "GET", "/api/v1/files/k", "nonce-d"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("超过快照上限时应回 409，得到 %d", rec.Code)
	}
}

// 随机串相同但签名不对，仍然 401，不能借重放绕过校验。
func TestReplayStillNeedsValidSignature(t *testing.T) {
	s, k := newTestServer(t)
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	h.ServeHTTP(httptest.NewRecorder(), signed(t, k, "GET", "/api/v1/meta", "nonce-e"))

	r := signed(t, k, "GET", "/api/v1/meta", "nonce-e")
	r.Header.Set(HeaderSign, "deadbeef")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("签名不对应回 401，得到 %d", rec.Code)
	}
}

// 时间窗口之外的重放同样进不来，防重放的判定不依赖是否留了快照。
func TestReplayOutsideSkew(t *testing.T) {
	s, k := newTestServer(t)
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	h.ServeHTTP(httptest.NewRecorder(), signed(t, k, "GET", "/api/v1/meta", "nonce-f"))

	u, _ := url.Parse("/api/v1/meta")
	old := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	r := httptest.NewRequest("GET", "/api/v1/meta", nil)
	r.Header.Set(HeaderKeyID, k.ID)
	r.Header.Set(HeaderTime, old)
	r.Header.Set(HeaderNonce, "nonce-f")
	r.Header.Set(HeaderSign, Sign(k.Secret, Canonical("GET", u.Path, u.RawQuery, old, "nonce-f")))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("过期时间戳应回 401，得到 %d", rec.Code)
	}
}

// 403 也要回放，否则同一个请求重试会从 403 变成 409，报错前后不一致。
func TestReplayOfForbidden(t *testing.T) {
	s, _ := newTestServer(t)
	if _, err := s.ks.Create(config.APIKey{ID: "user", Secret: testSecret}); err != nil {
		t.Fatal(err)
	}
	u, ok := s.ks.Get("user")
	if !ok {
		t.Fatal("凭据没写进库")
	}
	h := s.secure(true, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	first := httptest.NewRecorder()
	h.ServeHTTP(first, signed(t, u, "GET", "/api/v1/admin/status", "nonce-h"))
	if first.Code != http.StatusForbidden {
		t.Fatalf("非管理凭据应回 403，得到 %d", first.Code)
	}
	again := httptest.NewRecorder()
	h.ServeHTTP(again, signed(t, u, "GET", "/api/v1/admin/status", "nonce-h"))
	if again.Code != http.StatusForbidden {
		t.Fatalf("重放应回 403，得到 %d：%s", again.Code, again.Body.String())
	}
	if again.Header().Get("X-Replay") != "1" {
		t.Fatal("重放应带 X-Replay: 1")
	}
}

// 不同的随机串互不影响，各自执行一次。
func TestDistinctNoncesRunSeparately(t *testing.T) {
	s, k := newTestServer(t)
	var calls int32
	h := s.secure(false, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		writeJSON(w, http.StatusOK, map[string]any{"n": n})
	})

	a := httptest.NewRecorder()
	h.ServeHTTP(a, signed(t, k, "GET", "/api/v1/meta", "nonce-g1"))
	b := httptest.NewRecorder()
	h.ServeHTTP(b, signed(t, k, "GET", "/api/v1/meta", "nonce-g2"))
	if a.Body.String() == b.Body.String() {
		t.Fatalf("两个随机串应各执行一次，两次响应体相同：%s", a.Body.String())
	}
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("应执行 2 次，实际 %d 次", n)
	}
}
