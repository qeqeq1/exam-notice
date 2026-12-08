// Package keystore 保存调用凭据，支持运行时新增、吊销与限额修改。
//
// 凭据是一小份配置，读取走内存，写入立即落盘。落盘有两处可选：data 目录下的
// keys.json，或者通知数据所在的那个 SQLite 库。首次启动时从 config.json 的
// api_keys 迁移生成。
package keystore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"exam-notice/internal/config"
)

var (
	// ErrNotFound 表示凭据不存在。
	ErrNotFound = errors.New("凭据不存在")
	// ErrExists 表示凭据名重复。
	ErrExists = errors.New("凭据名已存在")
	// ErrBadID 表示凭据名不合法。
	ErrBadID = errors.New("凭据名只能包含字母、数字、下划线与短横线，长度 2 到 32")
	// ErrLastAdmin 表示不允许删掉最后一个管理凭据。
	ErrLastAdmin = errors.New("至少要保留一个管理凭据")
)

// reID 限制凭据名，避免拿它拼路径或日志时出问题。
var reID = regexp.MustCompile(`^[A-Za-z0-9_-]{2,32}$`)

// Usage 是单个凭据的调用计数。只留在内存，重启清零。
type Usage struct {
	Requests     uint64 `json:"requests"`
	Unauthorized uint64 `json:"unauthorized"`
	RateLimited  uint64 `json:"rate_limited"`
	SeatQueries  uint64 `json:"seat_queries"`
	LastSeenAt   string `json:"last_seen_at,omitempty"`
	LastPath     string `json:"last_path,omitempty"`
}

// Storage 是凭据的落盘方式。凭据数量很少，每次改动整体覆盖写。
type Storage interface {
	// Source 返回给人看的来源说明，出现在启动日志与后台状态里。
	Source() string
	// Load 读取全部凭据，没有数据时返回空切片与 nil。
	Load() ([]config.APIKey, error)
	// Save 覆盖写入全部凭据。
	Save([]config.APIKey) error
}

// Store 是凭据与调用计数的容器。
type Store struct {
	st    Storage
	mu    sync.RWMutex
	keys  []config.APIKey
	usage map[string]*Usage
	// unknown 记录凭据名不存在的调用次数，这类请求没有归属，只能整体统计。
	unknown uint64
}

// file 是 keys.json 的结构。加一层对象方便以后扩展字段。
type file struct {
	Keys []config.APIKey `json:"keys"`
}

// Open 打开以 JSON 文件落盘的凭据存储。
func Open(path string, seed []config.APIKey) (*Store, error) {
	return OpenWith(&fileStorage{path: path}, seed)
}

// OpenWith 用指定的落盘方式打开凭据存储。没有数据时用 seed 写入一份，
// 完成从 config.json 的迁移。
func OpenWith(st Storage, seed []config.APIKey) (*Store, error) {
	s := &Store{st: st, usage: map[string]*Usage{}}
	keys, err := st.Load()
	if err != nil {
		return nil, err
	}
	if len(keys) > 0 {
		s.keys = keys
		for i := range s.keys {
			s.normalize(&s.keys[i])
		}
		return s, nil
	}
	s.keys = make([]config.APIKey, 0, len(seed))
	s.keys = append(s.keys, seed...)
	for i := range s.keys {
		s.normalize(&s.keys[i])
	}
	if err := s.save(); err != nil {
		return nil, err
	}
	return s, nil
}

// Source 返回凭据的存放位置说明。
func (s *Store) Source() string { return s.st.Source() }

// Close 释放底层资源。JSON 落盘没有连接要关，SQLite 落盘需要关库。
func (s *Store) Close() error {
	if c, ok := s.st.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

func (s *Store) normalize(k *config.APIKey) {
	if k.RatePerMin <= 0 {
		k.RatePerMin = 120
	}
	if k.Burst <= 0 {
		k.Burst = 30
	}
	if k.MaxSIDsPerMin <= 0 {
		k.MaxSIDsPerMin = 60
	}
}

// Get 按名字取凭据。
func (s *Store) Get(id string) (config.APIKey, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.keys {
		if k.ID == id {
			return k, true
		}
	}
	return config.APIKey{}, false
}

// List 返回全部凭据的副本，含密钥。只在管理接口里用，下发前要脱敏。
func (s *Store) List() []config.APIKey {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]config.APIKey, len(s.keys))
	copy(out, s.keys)
	return out
}

// Create 新增凭据。secret 为空时随机生成。
func (s *Store) Create(k config.APIKey) (config.APIKey, error) {
	if !reID.MatchString(k.ID) {
		return config.APIKey{}, ErrBadID
	}
	if k.Secret == "" {
		k.Secret = config.NewSecret()
	}
	if len(k.Secret) < 16 {
		return config.APIKey{}, errors.New("密钥至少 16 位")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, old := range s.keys {
		if old.ID == k.ID {
			return config.APIKey{}, ErrExists
		}
	}
	s.normalize(&k)
	s.keys = append(s.keys, k)
	if err := s.save(); err != nil {
		s.keys = s.keys[:len(s.keys)-1]
		return config.APIKey{}, err
	}
	return k, nil
}

// Update 修改限额与备注。指针为 nil 的字段保持不变。
func (s *Store) Update(id string, rate, burst, maxSids *int, note *string) (config.APIKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.keys {
		if s.keys[i].ID != id {
			continue
		}
		old := s.keys[i]
		if rate != nil {
			s.keys[i].RatePerMin = *rate
		}
		if burst != nil {
			s.keys[i].Burst = *burst
		}
		if maxSids != nil {
			s.keys[i].MaxSIDsPerMin = *maxSids
		}
		if note != nil {
			s.keys[i].Note = *note
		}
		s.normalize(&s.keys[i])
		if err := s.save(); err != nil {
			s.keys[i] = old
			return config.APIKey{}, err
		}
		return s.keys[i], nil
	}
	return config.APIKey{}, ErrNotFound
}

// Delete 吊销凭据。删掉后签名与已签发的会话令牌同时失效。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	admins := 0
	for i, k := range s.keys {
		if k.ID == id {
			idx = i
		}
		if k.Admin {
			admins++
		}
	}
	if idx < 0 {
		return ErrNotFound
	}
	if s.keys[idx].Admin && admins <= 1 {
		return ErrLastAdmin
	}
	removed := s.keys[idx]
	s.keys = append(s.keys[:idx], s.keys[idx+1:]...)
	if err := s.save(); err != nil {
		s.keys = append(s.keys, removed)
		return err
	}
	delete(s.usage, id)
	return nil
}

// save 落盘。调用方必须已持锁或处于构造阶段。
func (s *Store) save() error { return s.st.Save(s.keys) }

// fileStorage 把凭据写成 keys.json，先写临时文件再改名。
type fileStorage struct{ path string }

func (f *fileStorage) Source() string { return f.path }

func (f *fileStorage) Load() ([]config.APIKey, error) {
	raw, err := os.ReadFile(f.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var x file
	if err := json.Unmarshal(raw, &x); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", f.path, err)
	}
	return x.Keys, nil
}

func (f *fileStorage) Save(keys []config.APIKey) error {
	raw, err := json.MarshalIndent(file{Keys: keys}, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(f.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

// Record 记录一次调用。kind 取 ok、401、429、seat。
func (s *Store) Record(id, kind, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := false
	for _, k := range s.keys {
		if k.ID == id {
			known = true
			break
		}
	}
	if !known {
		s.unknown++
		return
	}
	u := s.usage[id]
	if u == nil {
		u = &Usage{}
		s.usage[id] = u
	}
	switch kind {
	case "ok":
		u.Requests++
	case "401":
		u.Unauthorized++
	case "429":
		u.RateLimited++
	case "seat":
		u.SeatQueries++
	}
	u.LastSeenAt = time.Now().Format("2006-01-02 15:04:05")
	u.LastPath = path
}

// Usage 返回全部调用计数，键是凭据名。
func (s *Store) Usage() (map[string]Usage, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]Usage, len(s.usage))
	for id, u := range s.usage {
		out[id] = *u
	}
	return out, s.unknown
}
