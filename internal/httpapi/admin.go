package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/crawl"
	"exam-notice/internal/keystore"
	"exam-notice/internal/logx"
	"exam-notice/internal/model"
)

// --- 登录 ---

type loginReq struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in loginReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	in.ID = strings.TrimSpace(in.ID)
	in.Secret = strings.TrimSpace(in.Secret)
	if in.ID == "" || in.Secret == "" {
		writeError(w, http.StatusBadRequest, "需要提供凭据名与密钥")
		return
	}
	if !s.login.allow(in.ID, time.Now()) {
		writeError(w, http.StatusTooManyRequests, ErrTooManyLogin.Error())
		return
	}
	k, ok := s.ks.Get(in.ID)
	if !ok || !constantEqual(k.Secret, in.Secret) {
		s.login.fail(in.ID, time.Now())
		s.ks.Record(in.ID, "401", "/admin/login")
		writeError(w, http.StatusUnauthorized, "凭据名或密钥不正确")
		return
	}
	if !k.Admin {
		writeError(w, http.StatusForbidden, "该凭据无管理权限")
		return
	}
	s.login.reset(in.ID)
	tok, exp := s.auth.issueToken(k)

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    tok,
		Path:     s.cfg.BasePath + "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"token":      tok,
		"expires_at": exp.Format("2006-01-02 15:04:05"),
		"key":        maskKey(k),
	})
}

// handleLogout 清掉浏览器的会话 cookie。令牌本身无状态，仍在有效期内可用。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    "",
		Path:     s.cfg.BasePath + "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"key": maskKey(keyFrom(r.Context()))})
}

// maskKey 去掉密钥，只回传后台需要的字段。
func maskKey(k config.APIKey) map[string]any {
	sec := ""
	if k.Secret != "" {
		if len(k.Secret) > 8 {
			sec = k.Secret[:4] + "…" + k.Secret[len(k.Secret)-4:]
		} else {
			sec = "…"
		}
	}
	return map[string]any{
		"id":               k.ID,
		"admin":            k.Admin,
		"rate_per_min":     k.RatePerMin,
		"burst":            k.Burst,
		"max_sids_per_min": k.MaxSIDsPerMin,
		"note":             k.Note,
		"secret_hint":      sec,
	}
}

func constantEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// --- 状态与概览 ---

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := s.store.Stats()
	cur, last := s.journal.Snapshot()
	out := map[string]any{
		"ok":           true,
		"version":      s.version,
		"uptime":       humanSpan(time.Since(s.started)),
		"uptime_sec":   int64(time.Since(s.started).Seconds()),
		"generated_at": st.GeneratedAt,
		"data":         st,
		"running":      cur,
		"crawls":       last,
		"failures":     s.journal.ConsecutiveFailures(),
		"last_success": s.journal.LastSuccess(),
		"cache":        s.cacheStats(),
		"degraded":     s.journal.ConsecutiveFailures() >= 2,
		"keys":         len(s.ks.List()),
	}
	if s.planText != nil {
		out["plan"] = s.planText()
	}
	if s.nextRun != nil {
		if t, ok := s.nextRun(); ok {
			out["next_run"] = t.Format("2006-01-02 15:04:05")
			out["next_run_in_sec"] = int64(time.Until(t).Seconds())
			out["next_run_in"] = humanSpan(time.Until(t))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// cacheStats 统计缓存目录的条目，说明增量抓取能省掉多少请求。
func (s *Server) cacheStats() map[string]any {
	out := map[string]any{"pages": 0, "gone": 0, "sheets": 0, "bytes": int64(0)}
	entries, err := os.ReadDir(s.cfg.CacheDir)
	if err != nil {
		return out
	}
	var size int64
	pages, gone, sheets := 0, 0, 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		size += info.Size()
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".html":
			pages++
		case ".gone":
			gone++
		case ".xlsx":
			sheets++
		}
	}
	out["pages"], out["gone"], out["sheets"], out["bytes"] = pages, gone, sheets, size
	return out
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	st := s.store.Stats()
	categories := map[string]int{}
	columns := map[string]int{}
	withSheet := 0
	attachments := 0
	for _, n := range s.store.All() {
		categories[n.Category]++
		columns[n.Column]++
		attachments += len(n.Attachments)
		if n.Roster != nil {
			withSheet++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": st.GeneratedAt,
		"stats":        st,
		"categories":   categories,
		"columns":      columns,
		"attachments":  attachments,
		"with_sheet":   withSheet,
		"data_dir":     s.cfg.DataDir,
		"data_bytes":   dirSize(s.cfg.DataDir),
		"exams":        s.store.Exams(),
	})
}

func (s *Server) handleCrawlHistory(w http.ResponseWriter, r *http.Request) {
	cur, last := s.journal.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"running": cur, "items": last})
}

// --- 逐人名单 ---

// rosterRow 是签到单解析出的一行，供后台核对解析结果。
// 这份数据含全量学号与姓名，只挂在本文件的管理接口上，公开接口不返回。
type rosterRow struct {
	RoomNo  string `json:"room_no"`
	Room    string `json:"room"`
	Teacher string `json:"teacher,omitempty"`
	Seat    string `json:"seat"`
	SID     string `json:"sid"`
	Name    string `json:"name"`
	Klass   string `json:"klass,omitempty"`
}

// handleExamRoster 返回某场考试签到单解析出的逐人座位，支持按考场与关键词过滤。
// format=csv 时按当前过滤条件整份导出，用于和原件逐行对账。
func (s *Server) handleExamRoster(w http.ResponseWriter, r *http.Request) {
	n, ok := s.store.Notice(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "没有这条通知")
		return
	}
	if n.Roster == nil {
		writeError(w, http.StatusNotFound, "该通知没有可解析的签到单")
		return
	}

	q := r.URL.Query()
	room := strings.TrimSpace(q.Get("room"))
	kw := strings.ToLower(strings.TrimSpace(q.Get("q")))

	rooms := make([]map[string]any, 0, len(n.Roster.Groups))
	rows := make([]rosterRow, 0, n.Roster.Seats)
	allTotal := 0
	for _, g := range n.Roster.Groups {
		if len(g.People) == 0 {
			continue
		}
		allTotal += len(g.People)
		rooms = append(rooms, map[string]any{
			"room_no": g.RoomNo,
			"room":    g.Room,
			"teacher": g.Teacher,
			"count":   len(g.People),
		})
		if room != "" && g.RoomNo != room {
			continue
		}
		for _, p := range g.People {
			// 关键词同时匹配学号与姓名，学号带字母时大小写不敏感。
			if kw != "" &&
				!strings.Contains(strings.ToLower(p.SID), kw) &&
				!strings.Contains(strings.ToLower(p.Name), kw) {
				continue
			}
			rows = append(rows, rosterRow{
				RoomNo:  g.RoomNo,
				Room:    g.Room,
				Teacher: g.Teacher,
				Seat:    p.Seat,
				SID:     p.SID,
				Name:    p.Name,
				Klass:   p.Klass,
			})
		}
	}

	if q.Get("format") == "csv" {
		writeRosterCSV(w, n, rows)
		return
	}

	limit := atoiDefault(q.Get("limit"), 100)
	if limit > 500 {
		limit = 500
	}
	offset := atoiDefault(q.Get("offset"), 0)

	total := len(rows)
	page := []rosterRow{}
	if offset < total && limit > 0 {
		end := offset + limit
		if end > total {
			end = total
		}
		page = rows[offset:end]
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":          n.ID,
		"course":      n.Course,
		"exam_date":   n.ExamDate,
		"seats":       n.Roster.Seats,
		"all_total":   allTotal,
		"total":       total,
		"rooms":       rooms,
		"items":       page,
		"source_name": n.Roster.SourceName,
		"source_file": n.Roster.FileKey,
		"source_url":  n.Roster.SourceURL,
	})
}

// writeRosterCSV 输出带 BOM 的 UTF-8 CSV，Excel 直接打开中文不乱码。
func writeRosterCSV(w http.ResponseWriter, n *model.Notice, rows []rosterRow) {
	name := "座位表-" + n.Course + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(
		"attachment; filename=\"roster-%s.csv\"; filename*=UTF-8''%s", n.ID, url.PathEscape(name)))

	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"考场号", "教室", "任课教师", "座位号", "学号", "姓名", "班级"})
	for _, r := range rows {
		_ = cw.Write([]string{r.RoomNo, r.Room, r.Teacher, r.Seat, r.SID, r.Name, r.Klass})
	}
	cw.Flush()
}

// --- 凭据 ---

func (s *Server) handleKeys(w http.ResponseWriter, r *http.Request) {
	list := s.ks.List()
	usage, unknown := s.ks.Usage()
	out := make([]map[string]any, 0, len(list))
	for _, k := range list {
		m := maskKey(k)
		u := usage[k.ID]
		m["usage"] = u
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":         out,
		"unknown_calls": unknown,
		// keys_dir 是凭据的落盘位置，可能是 keys.json，也可能是库里的 keys 表。
		"keys_file":  s.ks.Source(),
		"persistent": true,
	})
}

func (s *Server) handleKeyCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID            string `json:"id"`
		Note          string `json:"note"`
		Admin         bool   `json:"admin"`
		RatePerMin    int    `json:"rate_per_min"`
		Burst         int    `json:"burst"`
		MaxSIDsPerMin int    `json:"max_sids_per_min"`
		Secret        string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<13)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	k, err := s.ks.Create(config.APIKey{
		ID:            strings.TrimSpace(in.ID),
		Secret:        strings.TrimSpace(in.Secret),
		Admin:         in.Admin,
		RatePerMin:    in.RatePerMin,
		Burst:         in.Burst,
		MaxSIDsPerMin: in.MaxSIDsPerMin,
		Note:          in.Note,
	})
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	logx.Info("新增凭据 %s（管理=%v），调用方需自行保存密钥", k.ID, k.Admin)
	// 密钥只在这里返回一次，之后列表接口只给前后四位。
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": maskKey(k), "secret": k.Secret})
}

func (s *Server) handleKeyUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		RatePerMin    *int    `json:"rate_per_min"`
		Burst         *int    `json:"burst"`
		MaxSIDsPerMin *int    `json:"max_sids_per_min"`
		Note          *string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<13)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	k, err := s.ks.Update(id, in.RatePerMin, in.Burst, in.MaxSIDsPerMin, in.Note)
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": maskKey(k)})
}

func (s *Server) handleKeyDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.ks.Delete(id); err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	logx.Info("吊销凭据 %s，其签名与后台会话立即失效", id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, keystore.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, keystore.ErrExists), errors.Is(err, keystore.ErrLastAdmin):
		return http.StatusConflict
	default:
		return http.StatusBadRequest
	}
}

// --- 分类规则 ---

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	set := crawl.LoadCategories(s.rulesPath)
	rules := make([]map[string]string, 0, len(set.Rules))
	for _, x := range set.Rules {
		rules = append(rules, map[string]string{"name": x.Name, "pattern": x.Pattern})
	}
	_, err := os.Stat(s.rulesPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"source":   set.Source,
		"exists":   err == nil,
		"path":     s.rulesPath,
		"fallback": set.Fallback,
		"rules":    rules,
	})
}

func (s *Server) handleRulesSave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Fallback string               `json:"fallback"`
		Rules    []crawl.CategoryRule `json:"rules"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取请求体失败")
		return
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if len(in.Rules) == 0 {
		writeError(w, http.StatusBadRequest, "至少需要一条规则")
		return
	}
	for _, x := range in.Rules {
		if strings.TrimSpace(x.Name) == "" || strings.TrimSpace(x.Pattern) == "" {
			writeError(w, http.StatusBadRequest, "规则名与匹配串都不能为空")
			return
		}
		// 正则写错会在分类时被静默跳过，这里先拦下来。
		if _, err := regexp.Compile(x.Pattern); err != nil {
			writeError(w, http.StatusBadRequest, "规则 "+x.Name+" 的正则不合法："+err.Error())
			return
		}
	}
	out := map[string]any{"fallback": in.Fallback, "categories": in.Rules}
	buf, _ := json.MarshalIndent(out, "", "  ")
	if err := writeFileAtomic(s.rulesPath, append(buf, '\n')); err != nil {
		writeError(w, http.StatusInternalServerError, "写入失败："+err.Error())
		return
	}
	logx.Info("分类规则已更新并生效，共 %d 条", len(in.Rules))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(in.Rules)})
}

// writeFileAtomic 先写临时文件再改名，避免写到一半留下坏文件。
func writeFileAtomic(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// --- 审计 ---

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	usage, unknown := s.ks.Usage()
	type row struct {
		ID string `json:"id"`
		keystore.Usage
		Admin bool   `json:"admin"`
		Note  string `json:"note"`
	}
	rows := []row{}
	for _, k := range s.ks.List() {
		rows = append(rows, row{ID: k.ID, Usage: usage[k.ID], Admin: k.Admin, Note: k.Note})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Requests > rows[j].Requests })
	writeJSON(w, http.StatusOK, map[string]any{
		"items":         rows,
		"unknown_calls": unknown,
		"note":          "计数自进程启动起累计，重启清零",
	})
}

// --- 小工具 ---

func humanSpan(d time.Duration) string {
	if d < 0 {
		return "-"
	}
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + " 秒"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " 分 " + strconv.Itoa(int(d.Seconds())%60) + " 秒"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " 小时 " + strconv.Itoa(int(d.Minutes())%60) + " 分"
	default:
		return strconv.Itoa(int(d.Hours())/24) + " 天 " + strconv.Itoa(int(d.Hours())%24) + " 小时"
	}
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
