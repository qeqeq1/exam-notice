// Command examd 是研究生院考试与座位查询服务的单文件入口。
//
// 用法：
//
//	examd init   -c config.json        生成配置文件与随机密钥
//	examd serve  -c config.json        启动接口服务
//	examd crawl  -c config.json        立即抓取一次并落盘
//	examd stats  -c config.json        打印数据摘要与凭据列表
//	examd lookup -c config.json -sid <学号>   本地查座位，不经网络
//	examd key    -id <名字>            生成一把新密钥
//	examd import -c config.json        把 notices.json 灌入 SQLite
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/crawl"
	"exam-notice/internal/httpapi"
	"exam-notice/internal/jobs"
	"exam-notice/internal/keystore"
	"exam-notice/internal/logx"
	"exam-notice/internal/store"
	"exam-notice/internal/webui"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "init":
		return cmdInit(rest)
	case "serve":
		return cmdServe(rest)
	case "crawl":
		return cmdCrawl(rest)
	case "stats":
		return cmdStats(rest)
	case "lookup":
		return cmdLookup(rest)
	case "key":
		return cmdKey(rest)
	case "import":
		return cmdImport(rest)
	case "version", "-v", "--version":
		fmt.Println("exam-notice", httpapi.Version)
		return 0
	case "help", "-h", "--help":
		usage()
		return 0
	}
	usage()
	return 2
}

func usage() {
	logx.Banner("exam-notice 研究生考试与座位查询服务 "+httpapi.Version, []string{
		"examd init   -c config.json          生成配置与随机密钥",
		"examd init   -deploy -c config.json  按云主机部署取值生成",
		"examd serve  -c config.json          启动接口服务",
		"examd crawl  -c config.json          立即抓取一次",
		"examd stats  -c config.json          数据摘要与凭据列表",
		"examd lookup -sid 202401010001       本地查座位",
		"examd key    -id app2 -note 客户端    生成新密钥",
		"examd import -c config.json          把 notices.json 灌入 SQLite",
	})
}

func loadConfig(path string) (config.Config, bool) {
	cfg, err := config.Load(path)
	if err != nil {
		if os.IsNotExist(err) {
			logx.Error("配置文件 %s 不存在，先执行：examd init -c %s", path, path)
		} else {
			logx.Error("%v", err)
		}
		return cfg, false
	}
	return cfg, true
}

// openBackend 按配置打开存储后端。
//
// sqlite 模式先建库；json 模式读 notices.json，文件缺失时给空索引，
// 让服务先起来再自动抓取。sqlite 打不开属于配置问题，直接失败更清楚。
func openBackend(cfg config.Config) (store.Backend, error) {
	if cfg.Storage == config.StorageSQLite {
		sq, err := store.OpenSQLite(cfg.DBPath, cfg.DataDir)
		if err != nil {
			return nil, err
		}
		logx.Data("通知数据使用 SQLite：%s", cfg.DBPath)
		return sq, nil
	}
	st, err := store.Load(cfg.DataDir)
	if err != nil {
		logx.Warn("没有可用的数据集（%v），先给一个空索引，随后自动抓取", err)
		return store.NewEmpty(cfg.DataDir), nil
	}
	return st, nil
}

// openKeystore 按配置打开凭据存储。
//
// sqlite 模式把凭据放进通知数据同一个库，运维只需要备份一个文件；
// json 模式单独写一份 keys.json，方便手工查看与替换。
func openKeystore(cfg config.Config) (*keystore.Store, error) {
	if cfg.Storage == config.StorageSQLite {
		// 库里还没有凭据时，优先用 keys.json 里那份，其次用 config.json 的初始凭据。
		// 这样从 json 后端切过来不会丢掉切换前新增或改过的凭据。
		return keystore.OpenWithFile(filepath.Join(cfg.DataDir, "keys.json"), cfg.DBPath, cfg.Keys)
	}
	return keystore.Open(filepath.Join(cfg.DataDir, "keys.json"), cfg.Keys)
}

func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	conf := fs.String("c", "config.json", "配置文件输出路径")
	force := fs.Bool("force", false, "覆盖已存在的配置")
	deploy := fs.Bool("deploy", false, "按云主机部署生成：只监听本机、SQLite、关闭源文件下载")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if _, err := os.Stat(*conf); err == nil && !*force {
		logx.Warn("配置已存在：%s，如需重建请加 -force", *conf)
		return 1
	}
	cfg := config.Default()
	if *deploy {
		// 三项改动的理由见 deploy/README.md：
		// 监听回环是因为对外由反向代理负责，源文件是含全量学号的签到单原件，
		// 存储用 SQLite 便于单文件备份与直接查询。
		cfg.Listen = "127.0.0.1:8081"
		cfg.ServeSourceFiles = false
		cfg.Storage = config.StorageSQLite
	}
	if err := config.Save(*conf, cfg); err != nil {
		logx.Error("写入配置失败：%v", err)
		return 1
	}
	logx.Info("已生成 %s", *conf)
	if *deploy {
		logx.Data("部署模式：监听 %s，存储 %s，源文件下载 %s",
			cfg.Listen, cfg.Storage, onOff(cfg.ServeSourceFiles))
	}
	logx.Banner("初始凭据（只显示这一次，请妥善保存）", []string{
		"key_id : " + cfg.Keys[0].ID,
		"secret : " + cfg.Keys[0].Secret,
		"权限   : 管理（可触发抓取）",
		"限流   : " + fmt.Sprintf("%d 次/分钟，突发 %d", cfg.Keys[0].RatePerMin, cfg.Keys[0].Burst),
	})
	if *deploy {
		logx.Info("下一步：改 %s 权限 600，然后 ./examd crawl -c %s 先抓一次", *conf, *conf)
	}
	return 0
}

func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	conf := fs.String("c", "config.json", "配置文件路径")
	listen := fs.String("listen", "", "监听地址，覆盖配置")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, ok := loadConfig(*conf)
	if !ok {
		return 1
	}
	if *listen != "" {
		cfg.Listen = *listen
	}

	st, err := openBackend(cfg)
	if err != nil {
		logx.Error("存储后端不可用：%v", err)
		return 1
	}

	ks, err := openKeystore(cfg)
	if err != nil {
		logx.Error("凭据存储不可用：%v", err)
		return 1
	}
	logx.Data("凭据从 %s 读取，后续新增与吊销都写这里", ks.Source())

	journal := jobs.New(20)
	cr := newCrawler(cfg, st, journal)
	srv := httpapi.New(cfg, st, ks)
	srv.SetJournal(journal)
	srv.SetCrawler(cr.Sync)
	srv.SetAsyncCrawler(cr.Async)
	srv.SetRulesPath("rules.json")
	srv.SetCrawlSettings(
		func() httpapi.CrawlSettings {
			rate, cold, workers := cr.Settings()
			return httpapi.CrawlSettings{PoliteDelayMS: rate, ColdStartDelayMS: cold, Workers: workers}
		},
		func(in httpapi.CrawlSettings) (httpapi.CrawlSettings, error) {
			cur := httpapi.CrawlSettings{}
			cur.PoliteDelayMS, cur.ColdStartDelayMS, cur.Workers = cr.Settings()
			if in.PoliteDelayMS < 100 || in.PoliteDelayMS > 600000 {
				return cur, fmt.Errorf("常规间隔需在 100 到 600000 毫秒之间")
			}
			if in.ColdStartDelayMS < 0 || in.ColdStartDelayMS > 600000 {
				return cur, fmt.Errorf("冷启动间隔需在 0 到 600000 毫秒之间，0 表示不单独放宽")
			}
			if in.Workers < 1 || in.Workers > 32 {
				return cur, fmt.Errorf("并发数需在 1 到 32 之间")
			}
			cr.ApplySettings(in.PoliteDelayMS, in.ColdStartDelayMS, in.Workers)
			// 同步到本进程的配置副本，后台状态与写回文件都用这份。
			cfg.Crawl.PoliteDelayMS = in.PoliteDelayMS
			cfg.Crawl.ColdStartDelayMS = in.ColdStartDelayMS
			cfg.Crawl.Workers = in.Workers
			if err := config.Save(*conf, cfg); err != nil {
				return in, fmt.Errorf("参数已生效，但写回 %s 失败：%v", *conf, err)
			}
			return in, nil
		},
	)
	if cfg.Crawl.IntervalHours > 0 {
		srv.SetSchedule(
			func() (time.Time, bool) { return nextRun(time.Now(), cfg.Crawl), true },
			func() string { return planText(cfg.Crawl) },
		)
	}
	srv.SetWeb(webui.Handler(cfg.BasePath + "/admin"))
	if !webui.Built() {
		logx.Warn("后台前端未构建，%s/admin/ 只显示说明页；接口不受影响", cfg.BasePath)
	}

	printBanner(cfg, st, ks)

	// 数据新鲜度检查与定时抓取
	if cfg.Crawl.IntervalHours > 0 {
		go schedule(cfg, cr)
	}

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		logx.Info("接口服务已启动 %s%s", cfg.Listen, cfg.BasePath)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logx.Error("服务退出：%v", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	logx.Info("收到退出信号，等待在途请求结束")
	ctx, cancel := timeoutCtx(15 * time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		logx.Error("关闭失败：%v", err)
		return 1
	}
	logx.Info("已停止")
	return 0
}

func printBanner(cfg config.Config, st store.Backend, ks *keystore.Store) {
	s := st.Stats()
	addr := cfg.Listen
	if strings.HasPrefix(addr, ":") {
		addr = "0.0.0.0" + addr
	}
	lines := []string{
		fmt.Sprintf("监听地址   http://%s%s", addr, cfg.BasePath),
		fmt.Sprintf("管理后台   http://%s%s/admin/", addr, cfg.BasePath),
		fmt.Sprintf("数据时间   %s", orDash(s.GeneratedAt)),
		fmt.Sprintf("数据规模   %d 条通知，%d 条考试相关，%d 场有签到单，%d 条座位", s.Notices, s.Exams, s.WithRoster, s.Seats),
		fmt.Sprintf("抓取计划   %s，并发 %d，请求间隔 %s（冷启动 %s）",
			planText(cfg.Crawl), cfg.Crawl.Workers,
			(time.Duration(cfg.Crawl.PoliteDelayMS) * time.Millisecond).String(),
			(time.Duration(cfg.Crawl.ColdStartDelayMS) * time.Millisecond).String()),
		fmt.Sprintf("源文件下载 %s", onOff(cfg.ServeSourceFiles)),
		"座位查询   只接受学号，参数名 sid",
	}
	if cfg.ServeSourceFiles {
		lines = append(lines, "风险提示   源文件是原始签到单，含全量学号与姓名，仅对持有密钥的调用方开放")
	}
	logx.Banner("exam-notice "+httpapi.Version, lines)

	keys := ks.List()
	rows := make([][]string, 0, len(keys))
	for _, k := range keys {
		note := k.Note
		if note == "" {
			note = "-"
		}
		rows = append(rows, []string{
			k.ID, onOff(k.Admin), fmt.Sprintf("%d/分钟", k.RatePerMin),
			fmt.Sprintf("%d", k.MaxSIDsPerMin), note,
		})
	}
	logx.Table([]string{"凭据名称", "管理", "调用限流", "学号/分钟", "备注"}, rows)
}

func onOff(b bool) string {
	if b {
		return "开"
	}
	return "关"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func cmdCrawl(args []string) int {
	fs := flag.NewFlagSet("crawl", flag.ContinueOnError)
	conf := fs.String("c", "config.json", "配置文件路径")
	pages := fs.Int("pages", 0, "只抓前 N 页，0 表示全部")
	refresh := fs.Bool("refresh", false, "忽略缓存强制刷新")
	noRoster := fs.Bool("no-roster", false, "跳过签到单座位解析")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, ok := loadConfig(*conf)
	if !ok {
		return 1
	}
	if *noRoster {
		cfg.Crawl.FetchRosters = false
	}
	payload, err := crawl.NewRunner(cfg).Run(*pages, !*refresh)
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	logx.Banner("抓取结果", []string{
		fmt.Sprintf("通知总数   %d", payload.Total),
		fmt.Sprintf("考试相关   %d", payload.ExamCount),
		fmt.Sprintf("座位记录   %d", payload.SeatTotal),
		fmt.Sprintf("生成时间   %s", payload.GeneratedAt),
		fmt.Sprintf("落盘位置   %s/notices.json", cfg.DataDir),
	})
	return 0
}

func cmdStats(args []string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	conf := fs.String("c", "config.json", "配置文件路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, ok := loadConfig(*conf)
	if !ok {
		return 1
	}
	st, err := openBackend(cfg)
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	s := st.Stats()
	logx.Banner("数据摘要", []string{
		fmt.Sprintf("生成时间     %s", orDash(s.GeneratedAt)),
		fmt.Sprintf("通知总数     %d", s.Notices),
		fmt.Sprintf("考试相关     %d", s.Exams),
		fmt.Sprintf("有签到单     %d", s.WithRoster),
		fmt.Sprintf("座位记录     %d", s.Seats),
		fmt.Sprintf("学号数量     %d", s.Students),
		fmt.Sprintf("姓名数量     %d", s.Names),
	})
	exams := st.Exams()
	rows := make([][]string, 0, len(exams))
	for _, e := range exams {
		rows = append(rows, []string{
			e.ExamDate + " " + e.ExamStart, e.Course,
			fmt.Sprintf("%d", e.Rooms), fmt.Sprintf("%d", e.Seats), e.ID,
		})
	}
	logx.Table([]string{"考试时间", "课程", "考场数", "座位数", "通知 ID"}, rows)
	return 0
}

func cmdLookup(args []string) int {
	fs := flag.NewFlagSet("lookup", flag.ContinueOnError)
	conf := fs.String("c", "config.json", "配置文件路径")
	sid := fs.String("sid", "", "学号")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *sid == "" && fs.NArg() > 0 {
		*sid = fs.Arg(0)
	}
	if *sid == "" {
		logx.Error("需要 -sid 或直接给出学号")
		return 2
	}
	cfg, ok := loadConfig(*conf)
	if !ok {
		return 1
	}
	st, err := openBackend(cfg)
	if err != nil {
		logx.Error("%v", err)
		return 1
	}
	res := st.Lookup(*sid)
	if res.Count == 0 {
		logx.Warn("没有查到 %s 的座位记录", *sid)
		return 1
	}
	rows := make([][]string, 0, res.Count)
	for _, h := range res.Hits {
		rows = append(rows, []string{
			h.ExamDate + " " + h.ExamStart + "-" + h.ExamEnd,
			h.Course, h.RoomNo, h.Room, h.Seat, h.Name, h.Teacher,
		})
	}
	logx.Table([]string{"考试时间", "课程", "考场", "教室", "座位", "姓名", "任课教师"}, rows)
	return 0
}

func cmdKey(args []string) int {
	fs := flag.NewFlagSet("key", flag.ContinueOnError)
	id := fs.String("id", "", "凭据名称")
	note := fs.String("note", "", "备注")
	admin := fs.Bool("admin", false, "是否带管理权限")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *id == "" {
		logx.Error("需要 -id 指定凭据名称")
		return 2
	}
	k := config.APIKey{
		ID: *id, Secret: config.NewSecret(), Admin: *admin,
		RatePerMin: 120, Burst: 30, MaxSIDsPerMin: 60, Note: *note,
	}
	entry := fmt.Sprintf(`{"id":%q,"secret":%q,"admin":%t,"rate_per_min":%d,"burst":%d,"max_sids_per_min":%d,"note":%q}`,
		k.ID, k.Secret, k.Admin, k.RatePerMin, k.Burst, k.MaxSIDsPerMin, k.Note)
	logx.Info("凭据名称 %s，把下面一行加到 config.json 的 api_keys 数组里：", k.ID)
	fmt.Println(entry)
	logx.Warn("密钥只显示这一次，请立即保存；分发出去的密钥无法撤回，只能停用对应条目")
	return 0
}

func timeoutCtx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}
