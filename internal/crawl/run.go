package crawl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/logx"
	"exam-notice/internal/model"
	"exam-notice/internal/roster"
)

// Progress 是一次进度上报。Stage 是阶段名，Done 与 Total 是该阶段的条目数，
// Current 是正在处理的那一条，用于让后台看得出卡在哪里。
type Progress struct {
	Stage   string
	Done    int
	Total   int
	Current string
}

// Runner 承载一次完整抓取。
type Runner struct {
	Cfg       config.Config
	Fetcher   *Fetcher
	Cats      CategorySet
	RulesPath string
	// Workers 是详情页并发数。放原子变量是为了后台改完立即生效：
	// 抓取协程在进入详情页时读一次，不需要重启进程，也不会与设置协程撞上。
	Workers atomic.Int32
	// Report 由调用方注入，抓取过程中反复调用。为 nil 时不上报。
	Report func(Progress)
}

// report 上报一次进度，没有接回调时什么也不做。
func (r *Runner) report(stage string, done, total int, current string) {
	if r.Report != nil {
		r.Report(Progress{Stage: stage, Done: done, Total: total, Current: current})
	}
}

// ApplyDelay 按缓存状态选请求间隔。抓取开始时调用一次，后台改设置时也会调用。
//
// 缓存里一个新鲜页面都没有，说明这次要从零抓一百多个页面，按常规间隔会拖到
// 半小时以上，改用冷启动间隔；有缓存则大部分页面直接命中，真正发出去的请求
// 只有列表页那几条，用常规间隔不给对方添压力。
func (r *Runner) ApplyDelay() {
	normal := time.Duration(r.Cfg.Crawl.PoliteDelayMS) * time.Millisecond
	cold := time.Duration(r.Cfg.Crawl.ColdStartDelayMS) * time.Millisecond
	if cold <= 0 || r.Fetcher.Warm() {
		r.Fetcher.SetDelay(normal)
		return
	}
	logx.Data("缓存为空，本次按冷启动间隔 %s 抓取（常规 %s）", cold, normal)
	r.Fetcher.SetDelay(cold)
}

// NewRunner 按配置构造抓取器。
func NewRunner(cfg config.Config) *Runner {
	ttl := time.Duration(cfg.Crawl.CacheTTLMinute) * time.Minute
	delay := time.Duration(cfg.Crawl.PoliteDelayMS) * time.Millisecond
	timeout := time.Duration(cfg.Crawl.TimeoutSeconds) * time.Second
	r := &Runner{
		Cfg:       cfg,
		Fetcher:   NewFetcher(cfg.Crawl.BaseURL, cfg.CacheDir, ttl, delay, timeout),
		Cats:      LoadCategories("rules.json"),
		RulesPath: "rules.json",
	}
	r.Workers.Store(int32(cfg.Crawl.Workers))
	return r
}

// Run 执行完整抓取，返回并落盘数据。
func (r *Runner) Run(maxPages int, useCache bool) (*model.Payload, error) {
	start := time.Now()
	r.ApplyDelay()
	// 每次抓取都重新读分类规则，后台改完规则不必重启进程。
	r.Cats = LoadCategories(r.RulesPath)
	items := r.crawlIndex(maxPages)
	if len(items) == 0 {
		return nil, fmt.Errorf("列表页没有取到任何条目，检查网络或官网结构")
	}

	results := r.fetchDetails(items, useCache)
	sort.Slice(results, func(i, j int) bool {
		if results[i].Date != results[j].Date {
			return results[i].Date > results[j].Date
		}
		return results[i].Title > results[j].Title
	})

	examCount := 0
	for _, n := range results {
		if n.IsExam {
			examCount++
		}
	}
	logx.Step("详情完成，共 %d 条通知，其中考试相关 %d 条", len(results), examCount)

	seatTotal := 0
	if r.Cfg.Crawl.FetchRosters {
		seatTotal = r.enrichRosters(results, useCache)
	}

	payload := &model.Payload{
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05"),
		Source:      r.Cfg.Crawl.BaseURL + "/tzgg/list.htm",
		Total:       len(results),
		ExamCount:   examCount,
		SeatTotal:   seatTotal,
		Items:       results,
	}
	if err := r.save(payload); err != nil {
		return payload, err
	}
	logx.Step("抓取结束，耗时 %s", time.Since(start).Round(time.Millisecond))
	return payload, nil
}

// colPage 是一个栏目的首页与总页数，探页阶段得到。
type colPage struct {
	col   config.Column
	first string
	pages int
}

func (r *Runner) crawlIndex(maxPages int) []ListItem {
	// 先探每个栏目有多少页。请求间隔是硬限制，翻页要几分钟，
	// 不先探明页数就只能给一个估不准的进度。
	cols := r.Cfg.Crawl.Columns
	probe := make([]colPage, 0, len(cols))
	for i, col := range cols {
		r.report("列表页探页", i, len(cols), col.Path+" "+col.Name)
		// 列表页每次都取新的，否则缓存在有效期内会遮住新通知，按小时抓取就失去意义。
		first, err := r.Fetcher.FetchHTML(col.Path+"/list.htm", false)
		if err != nil {
			logx.Warn("栏目 %s 不可用，跳过：%v", col.Path, err)
			continue
		}
		total, pages := Counts(first)
		if maxPages > 0 && pages > maxPages {
			pages = maxPages
		}
		logx.Data("%s %s：%d 条，%d 页", col.Path, col.Name, total, pages)
		probe = append(probe, colPage{col: col, first: first, pages: pages})
	}

	// 首页已经在探页阶段取过，这里只算还要翻的页数。
	rest := 0
	for _, p := range probe {
		if p.pages > 1 {
			rest += p.pages - 1
		}
	}
	r.report("列表页探页", len(probe), len(cols), fmt.Sprintf("共 %d 页待翻", rest))

	var all []ListItem
	turned := 0
	for _, p := range probe {
		got := ParseList(p.first)
		for pg := 2; pg <= p.pages; pg++ {
			r.report("列表页翻页", turned, rest, fmt.Sprintf("%s 第 %d 页", p.col.Path, pg))
			page, err := r.Fetcher.FetchHTML(fmt.Sprintf("%s/list%d.htm", p.col.Path, pg), false)
			if err != nil {
				logx.Warn("  %s 第 %d 页失败，跳过：%v", p.col.Path, pg, err)
			} else {
				got = append(got, ParseList(page)...)
			}
			turned++
		}
		for i := range got {
			got[i].Column = p.col.Name
		}
		all = append(all, got...)
		logx.Data("  %s 实取 %d 条", p.col.Name, len(got))
	}

	seen := map[string]bool{}
	uniq := make([]ListItem, 0, len(all))
	for _, it := range all {
		if seen[it.Path] {
			continue
		}
		seen[it.Path] = true
		uniq = append(uniq, it)
	}
	logx.Data("去重后 %d 条", len(uniq))
	return uniq
}

func (r *Runner) fetchDetails(items []ListItem, useCache bool) []model.Notice {
	workers := int(r.Workers.Load())
	if workers < 1 {
		workers = 5
	}
	logx.Step("开始抓取 %d 个详情页，并发 %d", len(items), workers)
	r.report("详情页", 0, len(items), "")

	out := make([]model.Notice, len(items))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var done int64
	var mu sync.Mutex

	for i, it := range items {
		wg.Add(1)
		go func(i int, it ListItem) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			page, err := r.Fetcher.FetchHTML(it.Path, useCache)
			if err != nil {
				out[i] = fallbackNotice(it, r.Cfg.Crawl.BaseURL, r.Cats, err)
				logx.Warn("%s %s", statusWord(out[i].Status), trim(it.Title, 28))
			} else {
				out[i] = ParseDetail(page, r.Cfg.Crawl.BaseURL, it, r.Cats)
			}

			// 失败也计入完成数，否则进度条会卡在失败条目上不动。
			mu.Lock()
			done++
			n := int(done)
			mu.Unlock()
			// 上报与打日志放在锁外，避免慢操作拖住其他协程。
			r.report("详情页", n, len(items), it.Title)
			if n%20 == 0 {
				logx.Info("  详情进度 %d/%d", n, len(items))
			}
		}(i, it)
	}
	wg.Wait()
	return out
}

func statusWord(s string) string {
	switch s {
	case "gone":
		return "下线"
	case "error":
		return "失败"
	}
	return "完成"
}

func fallbackNotice(it ListItem, base string, cats CategorySet, err error) model.Notice {
	status := "error"
	if IsGone(err) {
		status = "gone"
	}
	isExam := strings.Contains(it.Title, "考试安排") ||
		strings.Contains(it.Title, "考场安排") ||
		strings.Contains(it.Title, "考试时间安排")
	course := ""
	if isExam {
		course = ExtractCourse(it.Title)
	}
	return model.Notice{
		ID:       Key(it.Path),
		Path:     it.Path,
		URL:      base + it.Path,
		Title:    it.Title,
		Date:     it.Date,
		Column:   it.Column,
		Category: cats.Classify(it.Title),
		Status:   status,
		IsExam:   isExam,
		Course:   course,
	}
}

// bookOf 返回通知附件里的签到单，没有时返回 nil。
func bookOf(n *model.Notice) *model.Attachment {
	for j := range n.Attachments {
		ext := strings.ToLower(n.Attachments[j].Ext)
		if ext == ".xlsx" || ext == ".xls" {
			return &n.Attachments[j]
		}
	}
	return nil
}

// enrichRosters 下载并解析各场考试的签到单 xlsx。
func (r *Runner) enrichRosters(items []model.Notice, useCache bool) int {
	filesDir := filepath.Join(r.Cfg.DataDir, "files")
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		logx.Error("创建附件目录失败：%v", err)
		return 0
	}
	// 先数一遍要处理的场次，进度条才有总数可用。
	pending := 0
	for i := range items {
		if items[i].IsExam && items[i].ExamDate != "" && bookOf(&items[i]) != nil {
			pending++
		}
	}
	total := 0
	attempted := 0
	for i := range items {
		n := &items[i]
		if !n.IsExam || n.ExamDate == "" {
			continue
		}
		book := bookOf(n)
		if book == nil {
			continue
		}
		r.report("签到单", attempted, pending, n.Course)
		attempted++
		local, err := r.Fetcher.FetchBytes(book.URL, ".xlsx")
		if err != nil {
			logx.Warn("签到单下载失败 %s：%v", n.Course, err)
			continue
		}
		people, meta, err := roster.Parse(local)
		if err != nil || len(people) == 0 {
			logx.Warn("签到单解析失败 %s：%v", n.Course, err)
			continue
		}
		key := Key(book.URL)
		dst := filepath.Join(filesDir, key+".xlsx")
		if err := copyFile(local, dst); err != nil {
			logx.Warn("原件落盘失败 %s：%v", n.Course, err)
			continue
		}
		n.Roster = &model.Roster{
			SourceURL:  book.URL,
			SourceName: book.Name,
			FileKey:    key,
			Seats:      len(people),
			SheetStart: meta.SheetStart,
			SheetEnd:   meta.SheetEnd,
			Groups:     roster.Group(people),
		}
		if meta.SheetStart != "" && n.ExamStart != "" && meta.SheetStart != n.ExamStart {
			logx.Warn("  签到单时间与公告不一致 %s：公告 %s-%s，签到单 %s-%s",
				n.Course, n.ExamStart, n.ExamEnd, meta.SheetStart, meta.SheetEnd)
		}
		total += len(people)
		logx.Data("  签到单 %s：%d 人，%d 个考场", n.Course, len(people), len(n.Roster.Groups))
	}
	r.report("签到单", attempted, pending, "")
	logx.Step("签到单处理完毕，%d 场有附件，合计 %d 条座位记录", attempted, total)
	return total
}

func copyFile(src, dst string) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, raw, 0o644)
}

func (r *Runner) save(p *model.Payload) error {
	// SQLite 模式下数据在 Replace 时写库，不再落一份 JSON，避免两份数据不一致。
	if r.Cfg.Storage == config.StorageSQLite {
		return nil
	}
	if err := os.MkdirAll(r.Cfg.DataDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", " ")
	if err != nil {
		return err
	}
	path := filepath.Join(r.Cfg.DataDir, "notices.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return err
	}
	logx.Data("数据已写入 %s（%d 字节）", path, len(raw))
	return nil
}

func trim(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
