// exam-notice 客户端示例：Go 标准库，单文件，可直接运行。
//
//	go run ./docs/examples/client_go 202401010001
//	go run ./docs/examples/client_go -exams
//
// 凭据与地址从环境变量读取：NJ_BASE、NJ_KEY_ID、NJ_KEY_SECRET。
package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Client 是带签名的最小客户端。
type Client struct {
	Base    string
	KeyID   string
	Secret  string
	HTTP    *http.Client
	timeNow func() time.Time
}

// New 构造客户端，超时给 15 秒。
func New(base, keyID, secret string) *Client {
	return &Client{
		Base:    strings.TrimRight(base, "/"),
		KeyID:   keyID,
		Secret:  secret,
		HTTP:    &http.Client{Timeout: 15 * time.Second},
		timeNow: time.Now,
	}
}

// sign 计算 HMAC-SHA256，五行原文用换行连接，输出十六进制小写。
func (c *Client) sign(method, path, rawQuery, ts, nonce string) string {
	canonical := strings.Join([]string{strings.ToUpper(method), path, rawQuery, ts, nonce}, "\n")
	m := hmac.New(sha256.New, []byte(c.Secret))
	m.Write([]byte(canonical))
	return hex.EncodeToString(m.Sum(nil))
}

// nonce 生成 32 位十六进制随机串。
func nonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// Get 发一个签名 GET 请求，路径与查询串分开传，便于签名与拼接用同一份原文。
func (c *Client) Get(path string, params url.Values) (map[string]any, error) {
	rawQuery := ""
	if params != nil {
		rawQuery = params.Encode()
	}
	ts := fmt.Sprintf("%d", c.timeNow().Unix())
	n := nonce()

	target := c.Base + path
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Key-Id", c.KeyID)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", n)
	req.Header.Set("X-Signature", c.sign(http.MethodGet, path, rawQuery, ts, n))
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("HTTP %d，响应不是合法 JSON", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		if msg, ok := out["error"].(string); ok {
			return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, nil
}

func main() {
	base := os.Getenv("NJ_BASE")
	if base == "" {
		base = "http://127.0.0.1:8081"
	}
	keyID, secret := os.Getenv("NJ_KEY_ID"), os.Getenv("NJ_KEY_SECRET")
	if keyID == "" || secret == "" {
		fmt.Fprintln(os.Stderr, "先设置环境变量 NJ_KEY_ID 与 NJ_KEY_SECRET")
		os.Exit(2)
	}

	cli := New(base, keyID, secret)
	args := os.Args[1:]
	if len(args) == 0 {
		dump(cli, "/api/v1/meta", nil)
		return
	}
	switch args[0] {
	case "-exams":
		data, err := cli.Get("/api/v1/exams", nil)
		check(err)
		for _, item := range data["exams"].([]any) {
			e := item.(map[string]any)
			fmt.Printf("%v %v  %v  %v  座位 %v\n",
				e["exam_date"], e["exam_start"], e["course"], e["location"], e["seats"])
		}
	case "-sid":
		dump(cli, "/api/v1/seat", url.Values{"sid": {args[1]}})
	default:
		dump(cli, "/api/v1/seat", url.Values{"sid": {args[0]}})
	}
}

func dump(cli *Client, path string, params url.Values) {
	data, err := cli.Get(path, params)
	check(err)
	raw, _ := json.MarshalIndent(data, "", "  ")
	fmt.Println(string(raw))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
