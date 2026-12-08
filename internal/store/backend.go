package store

import "exam-notice/internal/model"

// Backend 是通知与座位的查询接口。
//
// 两种实现：JSON 全量载入内存建索引（Store），以及 SQLite 按需查询（SQLite）。
// 接口方法覆盖接口层与管理后台的全部读路径，切换后端不改调用方。
type Backend interface {
	// Replace 用新的抓取结果整体替换，调用期间接口不中断。
	Replace(p *model.Payload)
	Stats() Stats
	GeneratedAt() string
	Lookup(q string) LookupResult
	Exams() []ExamSummary
	Notice(id string) (*model.Notice, bool)
	Notices(q NoticeQuery) ([]model.Notice, int, map[string]int)
	FilePath(key string) (string, bool)
	All() []model.Notice
}

// 编译期确认 JSON 实现满足接口。
var _ Backend = (*Store)(nil)
