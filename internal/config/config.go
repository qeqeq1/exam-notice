// Package config 负责配置文件的读取、生成与校验。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Column 是一个列表栏目。顺序固定，避免 map 遍历导致的抓取顺序抖动。
type Column struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// APIKey 是一个调用方凭据。Secret 只出现在服务端配置里，不下发。
type APIKey struct {
	ID            string `json:"id"`
	Secret        string `json:"secret"`
	Admin         bool   `json:"admin"`
	RatePerMin    int    `json:"rate_per_min"`
	Burst         int    `json:"burst"`
	MaxSIDsPerMin int    `json:"max_sids_per_min"`
	Note          string `json:"note,omitempty"`
}

// Crawl 是抓取相关配置。
type Crawl struct {
	BaseURL        string   `json:"base_url"`
	Columns        []Column `json:"columns"`
	MaxPages       int      `json:"max_pages"`
	Workers        int      `json:"workers"`
	CacheTTLMinute int      `json:"cache_ttl_minutes"`
	// PoliteDelayMS 是两次请求之间的最小间隔，单位毫秒。它是硬间隔，
	// 并发数再大也只有到点拿到令牌的请求能发出去。
	PoliteDelayMS int `json:"polite_delay_ms"`
	// ColdStartDelayMS 是缓存为空、需要全量抓取时的间隔，单位毫秒。
	// 冷启动有一百多个页面要取，按常规间隔会拖到半小时以上。
	ColdStartDelayMS int  `json:"cold_start_delay_ms"`
	FetchRosters     bool `json:"fetch_rosters"`
	IntervalHours    int  `json:"interval_hours"`
	WindowStart      int  `json:"window_start_hour"`
	WindowEnd        int  `json:"window_end_hour"`
	TimeoutSeconds   int  `json:"timeout_seconds"`
}

// Config 是服务全部可配置项。
type Config struct {
	Listen           string   `json:"listen"`
	BasePath         string   `json:"base_path"`
	DataDir          string   `json:"data_dir"`
	CacheDir         string   `json:"cache_dir"`
	Storage          string   `json:"storage"`
	DBPath           string   `json:"db_path"`
	ServeSourceFiles bool     `json:"serve_source_files"`
	PublicBaseURL    string   `json:"public_base_url"`
	Keys             []APIKey `json:"api_keys"`
	Crawl            Crawl    `json:"crawl"`
}

// 存储后端取值。
const (
	StorageJSON   = "json"
	StorageSQLite = "sqlite"
)

// Default 返回一份可直接运行的默认配置，密钥随机生成。
func Default() Config {
	return Config{
		Listen:           ":8080",
		BasePath:         "",
		DataDir:          "data",
		CacheDir:         "cache",
		Storage:          StorageJSON,
		DBPath:           "data/examd.db",
		ServeSourceFiles: true,
		PublicBaseURL:    "",
		Keys: []APIKey{{
			ID:            "local",
			Secret:        NewSecret(),
			Admin:         true,
			RatePerMin:    600,
			Burst:         120,
			MaxSIDsPerMin: 300,
			Note:          "默认管理密钥，请按需分发与替换",
		}},
		Crawl: Crawl{
			BaseURL: "https://gs.example.edu.cn",
			Columns: []Column{
				{Path: "/tzgg", Name: "通知公告"},
				{Path: "/tzgg_15273", Name: "培养工作通知公告"},
				{Path: "/tzgg_18323", Name: "教育管理通知公告"},
				{Path: "/tzgg_4540", Name: "通知公告（旧）"},
			},
			MaxPages:         0,
			Workers:          5,
			CacheTTLMinute:   720,
			PoliteDelayMS:    10000,
			ColdStartDelayMS: 3000,
			FetchRosters:     true,
			IntervalHours:    2,
			WindowStart:      7,
			WindowEnd:        17,
			TimeoutSeconds:   30,
		},
	}
}

// NewSecret 生成 32 字节随机密钥的十六进制串。
func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("fallback-%d", os.Getpid())
	}
	return hex.EncodeToString(b)
}

// Load 读取配置文件并补齐缺省值。
func Load(path string) (Config, error) {
	cfg := Default()
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	cfg.normalize()
	return cfg, nil
}

// Save 写出配置文件，权限 0600，因为它含密钥。
func Save(path string, cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

func (c *Config) normalize() {
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if c.CacheDir == "" {
		c.CacheDir = "cache"
	}
	if c.Storage == "" {
		c.Storage = StorageJSON
	}
	if c.DBPath == "" {
		c.DBPath = filepath.Join(c.DataDir, "examd.db")
	}
	if c.Crawl.BaseURL == "" {
		c.Crawl.BaseURL = "https://gs.example.edu.cn"
	}
	c.Crawl.BaseURL = strings.TrimRight(c.Crawl.BaseURL, "/")
	if len(c.Crawl.Columns) == 0 {
		c.Crawl.Columns = Default().Crawl.Columns
	}
	if c.Crawl.Workers <= 0 {
		c.Crawl.Workers = 5
	}
	if c.Crawl.TimeoutSeconds <= 0 {
		c.Crawl.TimeoutSeconds = 30
	}
	if c.Crawl.PoliteDelayMS <= 0 {
		c.Crawl.PoliteDelayMS = 10000
	}
	if c.Crawl.ColdStartDelayMS <= 0 {
		c.Crawl.ColdStartDelayMS = 3000
	}
	if c.Crawl.CacheTTLMinute <= 0 {
		c.Crawl.CacheTTLMinute = 720
	}
	// 抓取时段：默认 07:00 到 17:00，时段内每 interval_hours 小时一次。
	if c.Crawl.WindowStart < 0 || c.Crawl.WindowStart > 23 {
		c.Crawl.WindowStart = 7
	}
	if c.Crawl.WindowEnd < 0 || c.Crawl.WindowEnd > 23 {
		c.Crawl.WindowEnd = 17
	}
	if c.Crawl.WindowStart > c.Crawl.WindowEnd {
		c.Crawl.WindowStart, c.Crawl.WindowEnd = 7, 17
	}
	if c.Crawl.IntervalHours < 0 {
		c.Crawl.IntervalHours = 0
	}
	c.BasePath = strings.TrimRight(c.BasePath, "/")
	if c.BasePath != "" && !strings.HasPrefix(c.BasePath, "/") {
		c.BasePath = "/" + c.BasePath
	}
	for i := range c.Keys {
		k := &c.Keys[i]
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
}

// Key 按键名查找凭据。
func (c Config) Key(id string) (APIKey, bool) {
	for _, k := range c.Keys {
		if k.ID == id {
			return k, true
		}
	}
	return APIKey{}, false
}
