package crawl

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// 请求间隔是硬限制：多个协程同时抓也不能突破，否则把间隔调到 10 秒也没有意义。
func TestFetcherGateSpacesRequests(t *testing.T) {
	var mu sync.Mutex
	var hits []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, time.Now())
		mu.Unlock()
		_, _ = w.Write([]byte("<html></html>"))
	}))
	defer srv.Close()

	const delay = 60 * time.Millisecond
	f := NewFetcher(srv.URL, t.TempDir(), time.Minute, delay, 5*time.Second)

	const n = 5
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := f.FetchHTML(fmt.Sprintf("/p%d.htm", i), false); err != nil {
				t.Errorf("请求失败：%v", err)
			}
		}(i)
	}
	wg.Wait()

	if len(hits) != n {
		t.Fatalf("实际发出 %d 个请求，期望 %d 个", len(hits), n)
	}
	// 留一成余量，避免计时器抖动造成误报。
	floor := delay * 9 / 10
	for i := 1; i < len(hits); i++ {
		if gap := hits[i].Sub(hits[i-1]); gap < floor {
			t.Errorf("第 %d 个请求距上一个只有 %s，应不小于 %s", i+1, gap, delay)
		}
	}
	if total := hits[n-1].Sub(hits[0]); total < floor*time.Duration(n-1) {
		t.Errorf("%d 个请求总耗时 %s，应不小于 %s", n, total, floor*time.Duration(n-1))
	}
}

// 缓存命中不发请求，因此也不该占用水位，否则抓取会被白白拖长。
func TestFetcherCacheHitSkipsGate(t *testing.T) {
	var mu sync.Mutex
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		count++
		mu.Unlock()
		_, _ = w.Write([]byte("<html>正文</html>"))
	}))
	defer srv.Close()

	f := NewFetcher(srv.URL, t.TempDir(), time.Minute, time.Hour, 5*time.Second)
	if _, err := f.FetchHTML("/a.htm", true); err != nil {
		t.Fatalf("首次请求失败：%v", err)
	}
	start := time.Now()
	body, err := f.FetchHTML("/a.htm", true)
	if err != nil {
		t.Fatalf("读缓存失败：%v", err)
	}
	if body != "<html>正文</html>" {
		t.Errorf("缓存内容不对：%q", body)
	}
	if spent := time.Since(start); spent > 2*time.Second {
		t.Errorf("读缓存用了 %s，说明仍然在等令牌", spent)
	}
	if count != 1 {
		t.Errorf("实际发出 %d 个请求，期望 1 个", count)
	}
}

// 冷启动放宽间隔要立刻生效，且不能把旧节拍带进来。
func TestFetcherSetDelayTakesEffect(t *testing.T) {
	var mu sync.Mutex
	var hits []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, time.Now())
		mu.Unlock()
		_, _ = w.Write([]byte("<html></html>"))
	}))
	defer srv.Close()

	f := NewFetcher(srv.URL, t.TempDir(), time.Minute, 300*time.Millisecond, 5*time.Second)
	for _, p := range []string{"/a.htm", "/b.htm"} {
		if _, err := f.FetchHTML(p, false); err != nil {
			t.Fatalf("请求失败：%v", err)
		}
	}
	f.SetDelay(40 * time.Millisecond)
	for _, p := range []string{"/c.htm", "/d.htm"} {
		if _, err := f.FetchHTML(p, false); err != nil {
			t.Fatalf("请求失败：%v", err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 4 {
		t.Fatalf("实际发出 %d 个请求，期望 4 个", len(hits))
	}
	if gap := hits[1].Sub(hits[0]); gap < 250*time.Millisecond {
		t.Errorf("切换前间隔 %s，应接近 300ms", gap)
	}
	if gap := hits[3].Sub(hits[2]); gap > 150*time.Millisecond {
		t.Errorf("切换后间隔 %s，应接近 40ms", gap)
	}
}

// 缓存为空才算冷启动；有新鲜页面就是增量；过期页面不算。
func TestFetcherWarm(t *testing.T) {
	dir := t.TempDir()
	f := NewFetcher("http://example.invalid", dir, time.Hour, time.Second, time.Second)
	if f.Warm() {
		t.Error("空目录应判为冷启动")
	}
	page := filepath.Join(dir, "a.html")
	if err := os.WriteFile(page, []byte("<html></html>"), 0o644); err != nil {
		t.Fatalf("写缓存失败：%v", err)
	}
	if !f.Warm() {
		t.Error("有未过期缓存应判为增量")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(page, old, old); err != nil {
		t.Fatalf("改时间失败：%v", err)
	}
	if f.Warm() {
		t.Error("过期缓存不应算作有缓存")
	}
}
