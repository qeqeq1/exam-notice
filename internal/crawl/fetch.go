// Package crawl 负责抓取研究生院官网的通知列表与详情，并解析成结构化数据。
package crawl

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrGone 表示页面已下线（4xx），不需要重试。
var ErrGone = errors.New("页面已下线")

// FetchError 是抓取错误的统一包装，Gone 为真时表示页面已删除。
type FetchError struct {
	URL  string
	Code int
	Gone bool
	Err  error
}

func (e *FetchError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.URL, e.Err)
	}
	return fmt.Sprintf("%s: HTTP %d", e.URL, e.Code)
}

func (e *FetchError) Unwrap() error { return e.Err }

// IsGone 判断错误是否属于页面下线。
func IsGone(err error) bool {
	var fe *FetchError
	if errors.As(err, &fe) {
		return fe.Gone
	}
	return false
}

// goneTTL 是下线页面的负缓存有效期。官方把旧通知删掉后不会恢复，
// 一天之内不重复请求，免得每次定时抓取都去撞 34 个 410。
const goneTTL = 24 * time.Hour

// Fetcher 带磁盘缓存、重试与请求间隔的抓取器。
type Fetcher struct {
	Base     string
	CacheDir string
	TTL      time.Duration
	hc       *http.Client

	// tokens 是请求节拍器。容量 1，每过一个间隔投放一个，取走才发下一个请求。
	// 用节拍器而不是比时间戳，是因为时间戳在并发时判不出先后：两个协程可以
	// 同时通过检查，各发一个请求。取令牌是排他的，并发数再多也只有一个能发。
	tokens chan struct{}

	mu    sync.Mutex
	delay time.Duration
	stop  chan struct{}
}

// NewFetcher 构造抓取器。delay 是两次请求之间的最小间隔，0 表示不限速。
func NewFetcher(base, cacheDir string, ttl time.Duration, delay time.Duration, timeout time.Duration) *Fetcher {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	f := &Fetcher{
		Base:     strings.TrimRight(base, "/"),
		CacheDir: cacheDir,
		TTL:      ttl,
		hc: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("重定向过多")
				}
				return nil
			},
		},
	}
	if delay > 0 {
		f.tokens = make(chan struct{}, 1)
		// 先放一个令牌，第一个请求立刻就能发，不用空等一个间隔。
		f.tokens <- struct{}{}
		f.mu.Lock()
		f.restart(delay)
		f.mu.Unlock()
	}
	return f
}

// SetDelay 修改请求间隔，用于冷启动时放宽。下一个令牌马上按新间隔投放，
// 已经在等的协程不受影响，最多多等一个旧间隔。
func (f *Fetcher) SetDelay(d time.Duration) {
	if d <= 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tokens == nil || f.delay == d {
		return
	}
	f.restart(d)
}

// restart 换掉节拍器。调用方必须已持锁。
func (f *Fetcher) restart(d time.Duration) {
	f.delay = d
	if f.stop != nil {
		close(f.stop)
	}
	stop := make(chan struct{})
	f.stop = stop
	go f.pace(d, stop)
}

// Delay 返回当前请求间隔，供日志与状态接口显示。
func (f *Fetcher) Delay() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.delay
}

// pace 按固定间隔投放令牌。没人取时缓冲是满的，投放被跳过，
// 因此空闲一段时间不会攒出一串令牌，之后连着发一批请求。
func (f *Fetcher) pace(d time.Duration, stop chan struct{}) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			select {
			case f.tokens <- struct{}{}:
			default:
			}
		}
	}
}

// Warm 判断缓存里有没有还新鲜的页面。一个都没有说明是冷启动，
// 这次要全量请求，间隔可以放宽；有缓存则是增量，请求数很少，不必抢。
func (f *Fetcher) Warm() bool {
	entries, err := os.ReadDir(f.CacheDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".html") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if f.TTL <= 0 || time.Since(info.ModTime()) < f.TTL {
			return true
		}
	}
	return false
}

// gate 取一个请求令牌，没有令牌就等待。
func (f *Fetcher) gate() {
	if f.tokens != nil {
		<-f.tokens
	}
}

func (f *Fetcher) abs(pathOrURL string) string {
	if strings.HasPrefix(pathOrURL, "http://") || strings.HasPrefix(pathOrURL, "https://") {
		return pathOrURL
	}
	if !strings.HasPrefix(pathOrURL, "/") {
		pathOrURL = "/" + pathOrURL
	}
	return f.Base + pathOrURL
}

// Key 返回 URL 的缓存键。
func Key(u string) string {
	sum := md5.Sum([]byte(u))
	return hex.EncodeToString(sum[:])[:12]
}

// FullKey 返回 32 位缓存键，用于附件缓存文件名。
func FullKey(u string) string {
	sum := md5.Sum([]byte(u))
	return hex.EncodeToString(sum[:])
}

func (f *Fetcher) cachePath(key, ext string) string {
	return filepath.Join(f.CacheDir, key+ext)
}

// markGone 写一个空的负缓存标记，表示这个页面已经下线。
func (f *Fetcher) markGone(key string) {
	if err := os.MkdirAll(f.CacheDir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(f.cachePath(key, ".gone"), nil, 0o644)
}

// httpGet 执行一次请求。每次请求前取一个节拍令牌，实际速率由 Delay 决定。
func (f *Fetcher) httpGet(url string) ([]byte, int, error) {
	f.gate()

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := f.hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

// FetchHTML 抓取页面文本，命中未过期的缓存时直接返回。
// 已下线的页面（410）会写一个负缓存标记，有效期内不再重复请求。
func (f *Fetcher) FetchHTML(pathOrURL string, useCache bool) (string, error) {
	url := f.abs(pathOrURL)
	key := Key(url)
	cp := f.cachePath(key, ".html")
	if useCache {
		if st, err := os.Stat(f.cachePath(key, ".gone")); err == nil && time.Since(st.ModTime()) < goneTTL {
			return "", &FetchError{URL: url, Code: 410, Gone: true}
		}
		if st, err := os.Stat(cp); err == nil && time.Since(st.ModTime()) < f.TTL {
			if raw, err := os.ReadFile(cp); err == nil {
				return string(raw), nil
			}
		}
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		body, code, err := f.httpGet(url)
		if err == nil && code >= 200 && code < 300 {
			if err := os.MkdirAll(f.CacheDir, 0o755); err == nil {
				_ = os.WriteFile(cp, body, 0o644)
				_ = os.Remove(f.cachePath(key, ".gone"))
			}
			return string(body), nil
		}
		if code >= 400 && code < 500 {
			if code == 404 || code == 410 {
				f.markGone(key)
			}
			return "", &FetchError{URL: url, Code: code, Gone: code == 404 || code == 410}
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("HTTP %d", code)
		}
		time.Sleep(time.Duration(attempt) * 1200 * time.Millisecond)
	}
	return "", &FetchError{URL: url, Err: lastErr}
}

// FetchBytes 下载附件到缓存目录，返回本地路径。附件缓存有效期是页面的 30 倍。
func (f *Fetcher) FetchBytes(rawURL, suffix string) (string, error) {
	url := f.abs(rawURL)
	cp := f.cachePath(FullKey(url), suffix)
	if st, err := os.Stat(cp); err == nil && time.Since(st.ModTime()) < f.TTL*30 {
		return cp, nil
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		body, code, err := f.httpGet(url)
		if err == nil && code >= 200 && code < 300 {
			if err := os.MkdirAll(f.CacheDir, 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(cp, body, 0o644); err != nil {
				return "", err
			}
			return cp, nil
		}
		if code >= 400 && code < 500 {
			return "", &FetchError{URL: url, Code: code, Gone: true}
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("HTTP %d", code)
		}
		time.Sleep(time.Duration(attempt) * 1500 * time.Millisecond)
	}
	return "", &FetchError{URL: url, Err: lastErr}
}
