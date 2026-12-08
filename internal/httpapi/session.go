package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"exam-notice/internal/config"
)

// 管理后台的浏览器会话。
//
// 后台页面不保存密钥：登录时用凭据名与密钥换一个短期令牌，令牌用该凭据的密钥签名。
// 校验时重新从 keystore 取密钥，因此吊销凭据会让已签发的令牌立即失效。
// 令牌本身不含任何权限信息，只含凭据名与过期时间。

const (
	// SessionCookie 是浏览器会话用的 cookie 名。
	SessionCookie = "nx_session"
	// sessionTTL 是会话有效期。
	sessionTTL = 8 * time.Hour
	// loginWindow 是登录失败计数的统计窗口。
	loginWindow = 5 * time.Minute
	// loginBurst 是窗口内允许的失败次数，超过即锁定该凭据名的登录。
	loginBurst = 5
)

var (
	// ErrNoSession 表示没有可用的会话令牌。
	ErrNoSession = errors.New("缺少会话令牌")
	// ErrSessionExpired 表示令牌过期。
	ErrSessionExpired = errors.New("会话已过期，请重新登录")
	// ErrSessionBad 表示令牌签名不匹配。
	ErrSessionBad = errors.New("会话令牌无效")
	// ErrTooManyLogin 表示登录失败次数过多。
	ErrTooManyLogin = errors.New("登录失败次数过多，请 5 分钟后再试")
)

// issueToken 为凭据签发会话令牌。格式为 base64url(名称).过期秒.签名。
func (a *Authenticator) issueToken(k config.APIKey) (string, time.Time) {
	exp := a.now().Add(sessionTTL).Unix()
	body := encodeID(k.ID) + "." + strconv.FormatInt(exp, 10)
	return body + "." + a.signSession(k.Secret, body), time.Unix(exp, 0)
}

func (a *Authenticator) signSession(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("admin|" + body))
	return hex.EncodeToString(m.Sum(nil))
}

// verifyToken 校验会话令牌并返回对应凭据。凭据被吊销时同样返回无效。
func (a *Authenticator) verifyToken(tok string) (config.APIKey, error) {
	if tok == "" {
		return config.APIKey{}, ErrNoSession
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return config.APIKey{}, ErrSessionBad
	}
	id, err := decodeID(parts[0])
	if err != nil {
		return config.APIKey{}, ErrSessionBad
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return config.APIKey{}, ErrSessionBad
	}
	if a.now().Unix() > exp {
		return config.APIKey{}, ErrSessionExpired
	}
	k, ok := a.ks.Get(id)
	if !ok {
		return config.APIKey{}, ErrSessionBad
	}
	want := a.signSession(k.Secret, parts[0]+"."+parts[1])
	if !hmac.Equal([]byte(want), []byte(parts[2])) {
		return config.APIKey{}, ErrSessionBad
	}
	return k, nil
}

func encodeID(id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(id))
}

func decodeID(s string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// tokenFrom 从 Authorization 头或 cookie 里取令牌。命令行用前者，浏览器用后者。
func tokenFrom(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		if strings.HasPrefix(strings.ToLower(h), "bearer ") {
			return strings.TrimSpace(h[7:])
		}
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		return c.Value
	}
	return ""
}

// loginLimiter 按凭据名限制登录失败次数，防止拿后台页面爆破密钥。
type loginLimiter struct {
	mu    sync.Mutex
	fails map[string]*loginRecord
}

type loginRecord struct {
	count int
	first time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{fails: map[string]*loginRecord{}}
}

// allow 判断是否还允许尝试。窗口内失败次数达到上限时拒绝。
func (l *loginLimiter) allow(id string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.fails[id]
	if r == nil || now.Sub(r.first) > loginWindow {
		return true
	}
	return r.count < loginBurst
}

// fail 记一次失败。
func (l *loginLimiter) fail(id string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.fails[id]
	if r == nil || now.Sub(r.first) > loginWindow {
		l.fails[id] = &loginRecord{count: 1, first: now}
		return
	}
	r.count++
}

// reset 登录成功后清空计数。
func (l *loginLimiter) reset(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, id)
}
