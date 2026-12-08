package httpapi

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/jobs"
	"exam-notice/internal/keystore"
	"exam-notice/internal/logx"
	"exam-notice/internal/model"
	"exam-notice/internal/store"
)

// Version 是服务版本号。
const Version = "1.0.0"

// Server 组装路由与依赖。
type Server struct {
	cfg     config.Config
	store   store.Backend
	auth    *Authenticator
	ks      *keystore.Store
	journal *jobs.Journal
	login   *loginLimiter
	version string
	started time.Time

	// crawlFn 由外部注入，同步执行一次完整抓取。
	crawlFn func(trigger string) (*model.Payload, error)
	// crawlAsync 与 crawlFn 相同，但在后台线程执行，供管理接口立即返回任务号。
	crawlAsync func(trigger string) (*jobs.Run, error)
	// nextRun 返回下一次计划抓取时刻，由调度方注入，避免接口层依赖调度实现。
	nextRun func() (time.Time, bool)
	// planText 返回抓取计划的可读描述。
	planText func() string
	// crawlGet 与 crawlSet 读写抓取参数，由 main 注入。
	crawlGet func() CrawlSettings
	crawlSet func(CrawlSettings) (CrawlSettings, error)
	// rulesPath 是分类规则文件路径，供后台查看与保存。
	rulesPath string
	// web 是打包进二进制的后台页面。
	web http.Handler
}

// CrawlSettings 是可以在后台直接改的抓取参数，改完立即生效并写回配置文件。
type CrawlSettings struct {
	// PoliteDelayMS 是两次请求之间的间隔，单位毫秒。
	PoliteDelayMS int `json:"polite_delay_ms"`
	// ColdStartDelayMS 是缓存为空时的间隔，0 表示不启用，与常规间隔一致。
	ColdStartDelayMS int `json:"cold_start_delay_ms"`
	// Workers 是抓取详情页的并发数。
	Workers int `json:"workers"`
}

// New 构造服务。
func New(cfg config.Config, st store.Backend, ks *keystore.Store) *Server {
	return &Server{
		cfg:       cfg,
		store:     st,
		auth:      NewAuthenticator(ks),
		ks:        ks,
		journal:   jobs.New(20),
		login:     newLoginLimiter(),
		version:   Version,
		started:   time.Now(),
		rulesPath: "rules.json",
	}
}

// SetCrawler 注入同步抓取函数，供管理接口触发。
func (s *Server) SetCrawler(fn func(trigger string) (*model.Payload, error)) { s.crawlFn = fn }

// SetAsyncCrawler 注入异步抓取函数。
func (s *Server) SetAsyncCrawler(fn func(trigger string) (*jobs.Run, error)) { s.crawlAsync = fn }

// SetSchedule 注入调度信息，用于状态接口展示下次抓取时刻。
func (s *Server) SetSchedule(next func() (time.Time, bool), plan func() string) {
	s.nextRun = next
	s.planText = plan
}

// SetJournal 把抓取历史交给接口层展示。
func (s *Server) SetJournal(j *jobs.Journal) { s.journal = j }

// SetCrawlSettings 注入抓取参数的读写函数。set 返回生效后的值，
// 三项都立即生效；校验不过时返回错误，服务端回 400。
func (s *Server) SetCrawlSettings(get func() CrawlSettings, set func(CrawlSettings) (CrawlSettings, error)) {
	s.crawlGet = get
	s.crawlSet = set
}

// SetRulesPath 设置分类规则文件路径。
func (s *Server) SetRulesPath(p string) { s.rulesPath = p }

// SetWeb 挂载后台页面。
func (s *Server) SetWeb(h http.Handler) { s.web = h }

// Handler 返回挂好中间件的顶层 handler。
func (s *Server) Handler() http.Handler {
	// 直接把子路径写进注册模式，不做 StripPrefix。
	// 这样 r.URL.Path 始终是调用方看到的完整路径，签名原文才不会因为反代前缀而不一致。
	prefix := s.cfg.BasePath
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+prefix+"/healthz", s.handleHealth)
	mux.Handle("GET "+prefix+"/api/v1/meta", s.secure(false, s.handleMeta))
	mux.Handle("GET "+prefix+"/api/v1/seat", s.secure(false, s.handleSeat))
	mux.Handle("GET "+prefix+"/api/v1/exams", s.secure(false, s.handleExams))
	mux.Handle("GET "+prefix+"/api/v1/exams/{id}", s.secure(false, s.handleExam))
	mux.Handle("GET "+prefix+"/api/v1/notices", s.secure(false, s.handleNotices))
	mux.Handle("GET "+prefix+"/api/v1/notices/{id}", s.secure(false, s.handleNotice))
	mux.Handle("GET "+prefix+"/api/v1/files/{key}", s.secure(false, s.handleFile))

	// 管理接口：登录免签，其余要求管理凭据或有效会话。
	mux.HandleFunc("POST "+prefix+"/api/v1/admin/login", s.handleLogin)
	mux.HandleFunc("POST "+prefix+"/api/v1/admin/logout", s.handleLogout)
	mux.Handle("GET "+prefix+"/api/v1/admin/me", s.secure(true, s.handleMe))
	mux.Handle("GET "+prefix+"/api/v1/admin/status", s.secure(true, s.handleStatus))
	mux.Handle("GET "+prefix+"/api/v1/admin/overview", s.secure(true, s.handleOverview))
	mux.Handle("POST "+prefix+"/api/v1/admin/crawl", s.secure(true, s.handleCrawl))
	mux.Handle("GET "+prefix+"/api/v1/admin/crawls", s.secure(true, s.handleCrawlHistory))
	mux.Handle("GET "+prefix+"/api/v1/admin/crawl/settings", s.secure(true, s.handleCrawlSettingsGet))
	mux.Handle("PATCH "+prefix+"/api/v1/admin/crawl/settings", s.secure(true, s.handleCrawlSettingsSave))
	mux.Handle("GET "+prefix+"/api/v1/admin/exams/{id}/roster", s.secure(true, s.handleExamRoster))
	mux.Handle("GET "+prefix+"/api/v1/admin/notices", s.secure(true, s.handleNotices))
	mux.Handle("GET "+prefix+"/api/v1/admin/keys", s.secure(true, s.handleKeys))
	mux.Handle("POST "+prefix+"/api/v1/admin/keys", s.secure(true, s.handleKeyCreate))
	mux.Handle("PATCH "+prefix+"/api/v1/admin/keys/{id}", s.secure(true, s.handleKeyUpdate))
	mux.Handle("DELETE "+prefix+"/api/v1/admin/keys/{id}", s.secure(true, s.handleKeyDelete))
	mux.Handle("GET "+prefix+"/api/v1/admin/rules", s.secure(true, s.handleRules))
	mux.Handle("PUT "+prefix+"/api/v1/admin/rules", s.secure(true, s.handleRulesSave))
	mux.Handle("GET "+prefix+"/api/v1/admin/audit", s.secure(true, s.handleAudit))

	if s.web != nil {
		mux.Handle("GET "+prefix+"/admin/", s.web)
		mux.Handle("GET "+prefix+"/admin", http.RedirectHandler(prefix+"/admin/", http.StatusMovedPermanently))
	}
	return s.logRequests(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"version":      s.version,
		"generated_at": s.store.GeneratedAt(),
	})
}

// replayWait 是重放请求等待首次请求写完响应的上限。
// 同步抓取会持续很久，超过上限就让首次请求自己跑完，调用方换新的随机串再发。
const replayWait = 10 * time.Second

// secure 包一层鉴权与限流。adminOnly 时还要求凭据带管理标记。
// 两种凭据都认：请求签名（脚本调用）与后台会话令牌（浏览器）。
func (s *Server) secure(adminOnly bool, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, entry, replayed, err := s.auth.Verify(r)
		if err != nil {
			if tok := tokenFrom(r); tok != "" {
				if k, e2 := s.auth.verifyToken(tok); e2 == nil {
					// 会话令牌没有随机串，不参与重放缓存。
					key, entry, replayed, err = k, nil, false, nil
				}
			}
		}
		if err != nil {
			s.ks.Record(r.Header.Get(HeaderKeyID), "401", r.URL.Path)
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if replayed {
			s.replay(w, key, r.URL.Path, entry)
			return
		}
		cw := &captureWriter{ResponseWriter: w}
		// 首次请求的响应留一份给重复投递的请求回放。
		store := func() {
			s.auth.finishNonce(entry, cw.code, cw.Header().Clone(), cw.buf, cw.over)
		}
		// 兜底：这条随机串已经被占用，任何提前返回或 panic 都要放行等待中的重放请求，
		// 否则它们会一直等到超时。close 可以重复调用。
		if entry != nil {
			defer entry.close()
		}
		if adminOnly && !key.Admin {
			writeError(cw, http.StatusForbidden, "该凭据无管理权限")
			store()
			return
		}
		if ok, wait := s.auth.Allow(key); !ok {
			s.ks.Record(key.ID, "429", r.URL.Path)
			cw.Header().Set("Retry-After", strconv.Itoa(wait))
			writeError(cw, http.StatusTooManyRequests, "调用过于频繁")
			store()
			return
		}
		kind := "ok"
		if strings.HasPrefix(r.URL.Path, s.cfg.BasePath+"/api/v1/seat") {
			kind = "seat"
		}
		s.ks.Record(key.ID, kind, r.URL.Path)
		r = r.WithContext(withKey(r.Context(), key))

		next(cw, r)
		store()
	})
}

// captureWriter 在写响应的同时留一份副本，供随机串重复时回放。
// 响应体超过上限后停止记录，只留状态码。
type captureWriter struct {
	http.ResponseWriter
	code int
	buf  []byte
	over bool
}

func (w *captureWriter) WriteHeader(c int) {
	if w.code == 0 {
		w.code = c
	}
	w.ResponseWriter.WriteHeader(c)
}

func (w *captureWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if !w.over {
		if len(w.buf)+len(b) > maxSnapBody {
			w.over = true
			w.buf = nil
		} else {
			w.buf = append(w.buf, b...)
		}
	}
	return w.ResponseWriter.Write(b)
}

// replay 把首次请求的响应原样再发一次。
//
// 走到这里的请求凭据与签名都通过了，只是随机串已经用过，来源通常是反向代理在
// 连接层重发或客户端超时重试。这里既不重新执行处理逻辑，也不再重复计数。
func (s *Server) replay(w http.ResponseWriter, key config.APIKey, path string, e *nonceEntry) {
	s.ks.Record(key.ID, "replay", path)
	if !e.wait(replayWait) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusConflict, "同一个随机串的请求正在处理，请用新的随机串重新发起")
		return
	}
	code, hdr, body, ok := s.auth.playback(e)
	if !ok {
		writeError(w, http.StatusConflict, "首次请求的响应未保留，请用新的随机串重新发起")
		return
	}
	copyHeader(w.Header(), hdr)
	w.Header().Set("X-Replay", "1")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func copyHeader(dst, src http.Header) {
	for k, vs := range src {
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	st := s.store.Stats()
	base := s.cfg.BasePath
	writeJSON(w, http.StatusOK, map[string]any{
		"service":      "exam-notice",
		"version":      s.version,
		"base_path":    base,
		"generated_at": st.GeneratedAt,
		"stats":        st,
		"source_files": s.cfg.ServeSourceFiles,
		"endpoints": []string{
			"GET " + base + "/api/v1/seat?sid=<学号>",
			"GET " + base + "/api/v1/exams",
			"GET " + base + "/api/v1/exams/{id}",
			"GET " + base + "/api/v1/notices",
			"GET " + base + "/api/v1/notices/{id}",
			"GET " + base + "/api/v1/files/{key}",
			"GET " + base + "/healthz",
		},
	})
}

// handleSeat 按学号查座位。只收学号，不接受姓名，避免把姓名当成学号去查。
func (s *Server) handleSeat(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSpace(r.URL.Query().Get("sid"))
	if sid == "" {
		writeError(w, http.StatusBadRequest, "需要提供学号，参数名 sid")
		return
	}
	key := keyFrom(r.Context())
	if !s.auth.ConsumeSID(key, sid) {
		writeError(w, http.StatusTooManyRequests, "学号查询次数超出该凭据的每分钟上限")
		return
	}
	writeJSON(w, http.StatusOK, s.store.Lookup(sid))
}

func (s *Server) handleExams(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": s.store.GeneratedAt(),
		"exams":        s.store.Exams(),
	})
}

func (s *Server) handleExam(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.store.Notice(id)
	if !ok {
		writeError(w, http.StatusNotFound, "没有这条通知")
		return
	}
	if n.Roster == nil {
		writeError(w, http.StatusNotFound, "该通知没有可解析的签到单")
		return
	}
	type roomView struct {
		RoomNo  string `json:"room_no"`
		Room    string `json:"room"`
		Teacher string `json:"teacher,omitempty"`
		Count   int    `json:"count"`
	}
	rooms := make([]roomView, 0, len(n.Roster.Groups))
	for _, g := range n.Roster.Groups {
		rooms = append(rooms, roomView{RoomNo: g.RoomNo, Room: g.Room, Teacher: g.Teacher, Count: len(g.People)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":           n.ID,
		"course":       n.Course,
		"exam_date":    n.ExamDate,
		"exam_start":   n.ExamStart,
		"exam_end":     n.ExamEnd,
		"location":     n.Location,
		"term":         n.Term,
		"seats":        n.Roster.Seats,
		"rooms":        rooms,
		"notice_url":   n.URL,
		"notice_title": n.Title,
		"source_file":  n.Roster.FileKey,
		"source_name":  n.Roster.SourceName,
		// 原始附件地址，可直接下载，不经过本服务；source_file 只有
		// serve_source_files 打开时才能用。
		"source_url": n.Roster.SourceURL,
		// 签到单抬头自己写了考试时段，个别通知与公告正文不一致，一并给出由调用方判断。
		"sheet_start": n.Roster.SheetStart,
		"sheet_end":   n.Roster.SheetEnd,
	})
}

func (s *Server) handleNotices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := atoiDefault(q.Get("limit"), 50)
	if limit > 300 {
		limit = 300
	}
	offset := atoiDefault(q.Get("offset"), 0)
	items, total, counts := s.store.Notices(store.NoticeQuery{
		Category: q.Get("category"),
		Column:   q.Get("column"),
		Keyword:  q.Get("q"),
		Limit:    limit,
		Offset:   offset,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": s.store.GeneratedAt(),
		"total":        total,
		"counts":       counts,
		"items":        items,
	})
}

func (s *Server) handleNotice(w http.ResponseWriter, r *http.Request) {
	n, ok := s.store.Notice(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "没有这条通知")
		return
	}
	out := *n
	if out.Roster != nil {
		out.SeatCount = out.Roster.Seats
		out.Roster = nil // 逐人名单不随通知返回
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.ServeSourceFiles {
		writeError(w, http.StatusForbidden, "该部署未开放源文件下载")
		return
	}
	key := r.PathValue("key")
	path, ok := s.store.FilePath(key)
	if !ok {
		writeError(w, http.StatusNotFound, "没有这个源文件")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", key+".xlsx"))
	w.Header().Set("Cache-Control", "private, max-age=600")
	http.ServeFile(w, r, path)
}

// handleCrawl 触发一次抓取。默认异步：立即返回任务记录，前端轮询进度。
// 带 sync=1 时同步等待，保持脚本调用的旧行为。
func (s *Server) handleCrawl(w http.ResponseWriter, r *http.Request) {
	if s.crawlFn == nil && s.crawlAsync == nil {
		writeError(w, http.StatusNotImplemented, "抓取功能未启用")
		return
	}
	if r.URL.Query().Get("sync") == "1" && s.crawlFn != nil {
		start := time.Now()
		payload, err := s.crawlFn("api")
		if err != nil {
			logx.Error("手动抓取失败：%v", err)
			writeError(w, http.StatusInternalServerError, "抓取失败："+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"generated_at": payload.GeneratedAt,
			"notices":      payload.Total,
			"exams":        payload.ExamCount,
			"seats":        payload.SeatTotal,
			"elapsed_ms":   time.Since(start).Milliseconds(),
		})
		return
	}
	run, err := s.crawlAsync("api")
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "task": run})
}

// handleCrawlSettingsGet 返回当前抓取参数。
func (s *Server) handleCrawlSettingsGet(w http.ResponseWriter, r *http.Request) {
	if s.crawlGet == nil {
		writeError(w, http.StatusNotImplemented, "抓取参数接口未启用")
		return
	}
	writeJSON(w, http.StatusOK, s.crawlGet())
}

// handleCrawlSettingsSave 修改抓取参数。改完立即生效，不需要重启。
func (s *Server) handleCrawlSettingsSave(w http.ResponseWriter, r *http.Request) {
	if s.crawlSet == nil {
		writeError(w, http.StatusNotImplemented, "抓取参数接口未启用")
		return
	}
	var in CrawlSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<13)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	out, err := s.crawlSet(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": out})
}

// --- 日志 ---

type statusWriter struct {
	http.ResponseWriter
	code int
	n    int
}

func (w *statusWriter) WriteHeader(c int) {
	w.code = c
	w.ResponseWriter.WriteHeader(c)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.n += n
	return n, err
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if strings.HasSuffix(r.URL.Path, "/healthz") {
			return
		}
		code := sw.code
		if code == 0 {
			code = http.StatusOK
		}
		keyID := r.Header.Get(HeaderKeyID)
		if keyID == "" {
			keyID = "-"
		}
		// 重放请求在日志里标出来，反向代理在重发时一眼能看出来。
		note := ""
		if w.Header().Get("X-Replay") == "1" {
			note = " 重放"
		}
		logx.Info("%-8s %-6s %-42s %3d %8s %7dB  %s%s",
			keyID, r.Method, r.URL.RequestURI(), code, humanDur(time.Since(start)), sw.n, clientIP(r), note)
	})
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// --- 小工具 ---

func writeJSON(w http.ResponseWriter, code int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"序列化失败"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return def
	}
	return n
}

// humanDur 把耗时格式化成微秒或毫秒，避免出现 0s。
func humanDur(d time.Duration) string {
	us := d.Microseconds()
	if us < 1000 {
		return strconv.FormatInt(us, 10) + "us"
	}
	return strconv.FormatFloat(float64(us)/1000, 'f', 2, 64) + "ms"
}
