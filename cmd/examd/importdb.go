package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"

	"exam-notice/internal/config"
	"exam-notice/internal/keystore"
	"exam-notice/internal/logx"
	"exam-notice/internal/model"
	"exam-notice/internal/store"
)

// cmdImport 把 notices.json 灌入 SQLite，用于切换后端或迁移旧数据。
// 导入后立刻读回统计并核对条数，避免出现「导入成功但数据不全」。
func cmdImport(args []string) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	conf := fs.String("c", "config.json", "配置文件路径")
	src := fs.String("from", "", "来源 notices.json，默认数据目录下的文件")
	dst := fs.String("to", "", "目标数据库，默认配置里的 db_path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, ok := loadConfig(*conf)
	if !ok {
		return 1
	}
	from := *src
	if from == "" {
		from = filepath.Join(cfg.DataDir, "notices.json")
	}
	to := *dst
	if to == "" {
		to = cfg.DBPath
	}

	raw, err := os.ReadFile(from)
	if err != nil {
		logx.Error("读取 %s 失败：%v", from, err)
		return 1
	}
	var p model.Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		logx.Error("解析 %s 失败：%v", from, err)
		return 1
	}
	logx.Data("来源 %s：%d 条通知，%d 条座位", from, p.Total, p.SeatTotal)

	sq, err := store.OpenSQLite(to, cfg.DataDir)
	if err != nil {
		logx.Error("打开数据库失败：%v", err)
		return 1
	}
	defer sq.Close()
	sq.Replace(&p)

	s := sq.Stats()
	okCount := p.Total == s.Notices
	okSeats := p.SeatTotal == s.Seats
	logx.Banner("导入结果", []string{
		"数据库   " + to,
		"通知     " + strconv.Itoa(s.Notices) + " 条（来源 " + strconv.Itoa(p.Total) + "）",
		"考试相关 " + strconv.Itoa(s.Exams) + " 条",
		"有签到单 " + strconv.Itoa(s.WithRoster) + " 场",
		"座位     " + strconv.Itoa(s.Seats) + " 条（来源 " + strconv.Itoa(p.SeatTotal) + "）",
		"学号     " + strconv.Itoa(s.Students) + " 个",
		"数据时间 " + s.GeneratedAt,
	})
	if !okCount || !okSeats {
		logx.Error("条数不一致：通知 %d/%d，座位 %d/%d", s.Notices, p.Total, s.Seats, p.SeatTotal)
		return 1
	}
	logx.Info("导入完成，条数与来源一致")

	// 凭据一起迁过来。keys.json 里的凭据可能已经与 config.json 不同（后台新增
	// 或吊销过），所以以 keys.json 为准，不能拿 cfg.Keys 当种子。
	if cfg.Storage == config.StorageSQLite {
		if code := importKeys(cfg); code != 0 {
			return code
		}
	}
	return 0
}

// importKeys 把 data 目录下的 keys.json 迁进库。库里已有凭据时不动。
func importKeys(cfg config.Config) int {
	path := filepath.Join(cfg.DataDir, "keys.json")
	if _, err := os.Stat(path); err != nil {
		logx.Data("没有 %s，凭据用配置里的 api_keys 初始化", path)
		return 0
	}
	// 文件存在就按文件内容写，不存在则保持库里现有数据；
	// 兜底用配置里的 api_keys，避免库被初始化成空表。
	ks, err := keystore.OpenWithFile(path, cfg.DBPath, cfg.Keys)
	if err != nil {
		logx.Error("迁移凭据失败：%v", err)
		return 1
	}
	defer ks.Close()
	logx.Info("凭据已迁入 %s，共 %d 条", cfg.DBPath, len(ks.List()))
	return 0
}
