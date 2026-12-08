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
	// ErrReplay 表示随机串重复使用。
	ErrReplay = errors.New("随机串重复")
	// ErrSignature 表示签名不匹配。
	ErrSignature = errors.New("签名不匹配")
)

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

	mu      sync.Mutex
	nonces  map[string]time.Time
	buckets map[string]*bucket
	sids    map[string]*sidWindow

	skew time.Duration
	now  func() time.Time
}

// NewAuthenticator 构造验证器。凭据从 keystore 现取，管理接口吊销后立即生效。
func NewAuthenticator(ks *keystore.Store) *Authenticator {
	a := &Authenticator{
		ks:      ks,
		nonces:  map[string]time.Time{},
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
		for n, exp := range a.nonces {
			if now.After(exp) {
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

// Verify 校验请求签名，返回对应凭据。
func (a *Authenticator) Verify(r *http.Request) (config.APIKey, error) {
	keyID := r.Header.Get(HeaderKeyID)
	ts := r.Header.Get(HeaderTime)
	nonce := r.Header.Get(HeaderNonce)
	sig := r.Header.Get(HeaderSign)
	if keyID == "" || ts == "" || nonce == "" || sig == "" {
		return config.APIKey{}, ErrNoCredential
	}
	key, ok := a.ks.Get(keyID)
	if !ok {
		return config.APIKey{}, ErrUnknownKey
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return config.APIKey{}, ErrSkew
	}
	reqTime := time.Unix(sec, 0)
	if d := a.now().Sub(reqTime); d > a.skew || d < -a.skew {
		return config.APIKey{}, ErrSkew
	}
	want := Sign(key.Secret, Canonical(r.Method, r.URL.Path, r.URL.RawQuery, ts, nonce))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(sig))) {
		return config.APIKey{}, ErrSignature
	}
	if !a.useNonce(keyID + "|" + nonce) {
		return config.APIKey{}, ErrReplay
	}
	return key, nil
}

func (a *Authenticator) useNonce(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, dup := a.nonces[id]; dup {
		return false
	}
	a.nonces[id] = a.now().Add(10 * time.Minute)
	return true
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
