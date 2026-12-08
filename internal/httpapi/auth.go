// Package httpapi 提供 JSON 接口、调用验证与请求日志。
package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/keystore"
)

// 请求头名称。
const (
	HeaderKeyID = "X-Key-Id"
	HeaderTime  = "X-Timestamp"
	HeaderNonce = "X-Nonce"
	HeaderSign  = "X-Signature"
)

var (
	// ErrNoCredential 表示请求没带签名头。
	ErrNoCredential = errors.New("缺少调用凭据")
	// ErrUnknownKey 表示 key 未登记。
	ErrUnknownKey = errors.New("凭据不存在")
	// ErrSkew 表示时间戳超出允许窗口。
	ErrSkew = errors.New("时间戳超出允许窗口")
	// ErrSignature 表示签名不匹配。
	ErrSignature = errors.New("签名不匹配")
)

const (
	// nonceTTL 是随机串的去重窗口。
	nonceTTL = 10 * time.Minute
	// maxSnapBody 是单条响应快照的字节上限，超过时只记状态码不留响应体。
	maxSnapBody = 1 << 20
	// maxSnapTotal 是全部响应快照占用的内存上限，超出时按占用时间先后丢弃最早的。
	maxSnapTotal = 32 << 20
)

// nonceEntry 是一个随机串的使用记录，同时保留首次请求的响应。
//
// 之所以保留响应而不是直接回 401：重复投递的来源通常是反向代理在连接层重发、
// 客户端超时重试，此时凭据与签名都是对的，回 401 会把正常调用判成失败。
// 回放首次的响应既不重复执行处理逻辑，也不给出任何新的信息。
//
// 除 done 以外，字段只能在持有 Authenticator.mu 时读写。
type nonceEntry struct {
	exp  time.Time
	done chan struct{}
	once sync.Once

	snap bool        // 是否留有可回放的响应
	code int         // 首次请求的状态码
	hdr  http.Header // 首次请求的响应头
	body []byte      // 首次请求的响应体
}

// close 标记首次请求已经处理完毕，唤醒等待中的重放请求。
func (e *nonceEntry) close() {
	e.once.Do(func() { close(e.done) })
}

// wait 等首次请求处理结束，超过 d 返回 false。
func (e *nonceEntry) wait(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-e.done:
		return true
	case <-t.C:
		return false
	}
}

type bucket struct {
	tokens float64
	last   time.Time
	rate   float64 // 每秒补充
	burst  float64
}

// sidWindow 记录某个 key 在一分钟窗口内查询过的学号集合，用于限制枚举。
type sidWindow struct {
	start time.Time
	seen  map[string]struct{}
}

// Authenticator 负责签名校验、防重放与限流。全部按 key 维度，不看 IP，
// 因为校园网出口是共用地址，按 IP 既会误伤也会被绕过。
type Authenticator struct {
	ks *keystore.Store

	mu        sync.Mutex
	nonces    map[string]*nonceEntry
	snapBytes int
	buckets   map[string]*bucket
	sids      map[string]*sidWindow

	skew time.Duration
	now  func() time.Time
}

// NewAuthenticator 构造验证器。凭据从 keystore 现取，管理接口吊销后立即生效。
func NewAuthenticator(ks *keystore.Store) *Authenticator {
	a := &Authenticator{
		ks:      ks,
		nonces:  map[string]*nonceEntry{},
		buckets: map[string]*bucket{},
		sids:    map[string]*sidWindow{},
		skew:    5 * time.Minute,
		now:     time.Now,
	}
	go a.gc()
	return a
}

func (a *Authenticator) gc() {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for range t.C {
		now := a.now()
		a.mu.Lock()
		for n, e := range a.nonces {
			if now.After(e.exp) {
				if e.snap {
					a.snapBytes -= len(e.body)
				}
				delete(a.nonces, n)
			}
		}
		for id, w := range a.sids {
			if now.Sub(w.start) > time.Minute {
				delete(a.sids, id)
			}
		}
		a.mu.Unlock()
	}
}

// Canonical 拼出待签名原文。客户端必须用同一顺序计算。
func Canonical(method, path, rawQuery, ts, nonce string) string {
	return strings.ToUpper(method) + "\n" + path + "\n" + rawQuery + "\n" + ts + "\n" + nonce
}

// Sign 计算 HMAC-SHA256 签名，十六进制小写。
func Sign(secret, canonical string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(canonical))
	return hex.EncodeToString(m.Sum(nil))
}

// Verify 校验请求签名，返回对应凭据与本次随机串的记录。
//
// replayed 为 true 表示这个随机串已经用过：此时不再当成错误，调用方应直接回放
// entry 里首次请求的响应，绝不能重新执行一遍处理逻辑，否则防重放就失效了。
// 首次使用时 entry 非空，处理完响应后必须调用 finishNonce 写入快照，
// 否则并发的重复投递会一直等到超时。
func (a *Authenticator) Verify(r *http.Request) (key config.APIKey, entry *nonceEntry, replayed bool, err error) {
	keyID := r.Header.Get(HeaderKeyID)
	ts := r.Header.Get(HeaderTime)
	nonce := r.Header.Get(HeaderNonce)
	sig := r.Header.Get(HeaderSign)
	if keyID == "" || ts == "" || nonce == "" || sig == "" {
		return config.APIKey{}, nil, false, ErrNoCredential
	}
	key, ok := a.ks.Get(keyID)
	if !ok {
		return config.APIKey{}, nil, false, ErrUnknownKey
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return config.APIKey{}, nil, false, ErrSkew
	}
	reqTime := time.Unix(sec, 0)
	if d := a.now().Sub(reqTime); d > a.skew || d < -a.skew {
		return config.APIKey{}, nil, false, ErrSkew
	}
	want := Sign(key.Secret, Canonical(r.Method, r.URL.Path, r.URL.RawQuery, ts, nonce))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(sig))) {
		return config.APIKey{}, nil, false, ErrSignature
	}
	first, entry := a.claimNonce(keyID + "|" + nonce)
	return key, entry, !first, nil
}

// claimNonce 占用一个随机串。first 为 true 表示首次使用，entry 是本次请求的记录；
// 为 false 时 entry 是首次请求的记录，调用方据此回放。
func (a *Authenticator) claimNonce(id string) (bool, *nonceEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e, ok := a.nonces[id]; ok {
		return false, e
	}
	e := &nonceEntry{exp: a.now().Add(nonceTTL), done: make(chan struct{})}
	a.nonces[id] = e
	return true, e
}

// finishNonce 记录首次请求的响应，供重复投递的请求回放。
// overflow 表示响应体中途就超过上限，此时只留状态码，重放方会要求换新的随机串。
func (a *Authenticator) finishNonce(e *nonceEntry, code int, hdr http.Header, body []byte, overflow bool) {
	if e == nil {
		return
	}
	if code == 0 {
		code = http.StatusOK
	}
	a.mu.Lock()
	if !overflow && len(body) <= maxSnapBody {
		for a.snapBytes+len(body) > maxSnapTotal && a.dropOldestSnapshotLocked(e) {
		}
		if a.snapBytes+len(body) <= maxSnapTotal {
			e.snap = true
			e.code = code
			e.hdr = hdr
			e.body = body
			a.snapBytes += len(body)
		}
	}
	a.mu.Unlock()
	e.close()
}

// dropOldestSnapshotLocked 丢弃最早那条快照的响应体，为新快照腾出内存。
// 随机串本身保留，防重放判定不受影响，只是那条的重放拿不到响应体。
func (a *Authenticator) dropOldestSnapshotLocked(keep *nonceEntry) bool {
	var oldest *nonceEntry
	for _, e := range a.nonces {
		if e == keep || !e.snap {
			continue
		}
		if oldest == nil || e.exp.Before(oldest.exp) {
			oldest = e
		}
	}
	if oldest == nil {
		return false
	}
	a.snapBytes -= len(oldest.body)
	oldest.snap = false
	oldest.hdr = nil
	oldest.body = nil
	return true
}

// playback 取出首次请求的响应快照。ok 为 false 表示没有留存可回放的响应。
func (a *Authenticator) playback(e *nonceEntry) (int, http.Header, []byte, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !e.snap {
		return 0, nil, nil, false
	}
	return e.code, e.hdr.Clone(), e.body, true
}

// Allow 按令牌桶判断该 key 是否可以继续调用。
func (a *Authenticator) Allow(key config.APIKey) (bool, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	b, ok := a.buckets[key.ID]
	if !ok {
		b = &bucket{
			tokens: float64(key.Burst),
			last:   now,
			rate:   float64(key.RatePerMin) / 60,
			burst:  float64(key.Burst),
		}
		a.buckets[key.ID] = b
	}
	if d := now.Sub(b.last).Seconds(); d > 0 {
		b.tokens += d * b.rate
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		wait := int((1 - b.tokens) / b.rate)
		if wait < 1 {
			wait = 1
		}
		return false, wait
	}
	b.tokens--
	return true, 0
}

// ConsumeSID 记录一次学号查询，超过该 key 每分钟的不同学号上限时拒绝，用于防枚举。
func (a *Authenticator) ConsumeSID(key config.APIKey, sid string) bool {
	if sid == "" {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	w, ok := a.sids[key.ID]
	if !ok || now.Sub(w.start) > time.Minute {
		w = &sidWindow{start: now, seen: map[string]struct{}{}}
		a.sids[key.ID] = w
	}
	sid = strings.ToUpper(sid)
	if _, seen := w.seen[sid]; seen {
		return true
	}
	if len(w.seen) >= key.MaxSIDsPerMin {
		return false
	}
	w.seen[sid] = struct{}{}
	return true
}

// KeyNote 返回凭据备注，用于日志。
func KeyNote(k config.APIKey) string {
	n := k.ID
	if k.Note != "" {
		n += "(" + k.Note + ")"
	}
	if k.Admin {
		n += "[管理]"
	}
	return n
}
