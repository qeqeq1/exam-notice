// Package store 把抓取产物装进内存并建立索引，供接口查询。
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"exam-notice/internal/model"
)

type hit struct {
	notice *model.Notice
	group  *model.SeatGroup
	seat   model.Seat
}

// Store 是只读索引。写操作只有 Load，用读写锁保护。
type Store struct {
	mu      sync.RWMutex
	payload model.Payload
	bySID   map[string][]hit
	byID    map[string]*model.Notice
	// nameCount 是不同姓名的数量，只用于数据摘要，因此只留计数不留索引。
	nameCount int
	dataDir   string
}

// Load 从数据目录读取 notices.json 并重建索引。
func Load(dataDir string) (*Store, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "notices.json"))
	if err != nil {
		return nil, err
	}
	var p model.Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("解析 notices.json 失败: %w", err)
	}
	s := &Store{dataDir: dataDir}
	s.apply(&p)
	return s, nil
}

func (s *Store) apply(p *model.Payload) {
	bySID := map[string][]hit{}
	byID := map[string]*model.Notice{}
	names := map[string]struct{}{}
	for i := range p.Items {
		n := &p.Items[i]
		byID[n.ID] = n
		if n.Roster == nil {
			continue
		}
		for gi := range n.Roster.Groups {
			g := &n.Roster.Groups[gi]
			for _, seat := range g.People {
				h := hit{notice: n, group: g, seat: seat}
				sid := strings.ToUpper(seat.SID)
				bySID[sid] = append(bySID[sid], h)
				if seat.Name != "" {
					names[seat.Name] = struct{}{}
				}
			}
		}
	}
	s.mu.Lock()
	s.payload = *p
	s.bySID = bySID
	s.byID = byID
	s.nameCount = len(names)
	s.mu.Unlock()
}

// Replace 用新的抓取结果热替换内存数据，接口不中断。
func (s *Store) Replace(p *model.Payload) { s.apply(p) }

// Stats 是数据摘要。
type Stats struct {
	GeneratedAt string `json:"generated_at"`
	Notices     int    `json:"notices"`
	Exams       int    `json:"exams"`
	Seats       int    `json:"seats"`
	Students    int    `json:"students"`
	Names       int    `json:"names"`
	WithRoster  int    `json:"exams_with_roster"`
}

// Stats 返回当前数据摘要。
func (s *Store) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	withRoster := 0
	for i := range s.payload.Items {
		if s.payload.Items[i].Roster != nil {
			withRoster++
		}
	}
	return Stats{
		GeneratedAt: s.payload.GeneratedAt,
		Notices:     s.payload.Total,
		Exams:       s.payload.ExamCount,
		Seats:       s.payload.SeatTotal,
		Students:    len(s.bySID),
		Names:       s.nameCount,
		WithRoster:  withRoster,
	}
}

// GeneratedAt 返回数据生成时间。
func (s *Store) GeneratedAt() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.payload.GeneratedAt
}

// toHit 把内部命中转成接口结构。
func (s *Store) toHit(h hit) model.SeatHit {
	today := time.Now().Format("2006-01-02")
	n := h.notice
	var file, src string
	if n.Roster != nil {
		file = n.Roster.FileKey
		src = n.Roster.SourceURL
	}
	return model.SeatHit{
		Course:     n.Course,
		ExamDate:   n.ExamDate,
		ExamStart:  n.ExamStart,
		ExamEnd:    n.ExamEnd,
		Location:   n.Location,
		RoomNo:     h.group.RoomNo,
		Room:       h.group.Room,
		Seat:       h.seat.Seat,
		SID:        h.seat.SID,
		Name:       h.seat.Name,
		Klass:      h.seat.Klass,
		Teacher:    h.group.Teacher,
		NoticeID:   n.ID,
		NoticeURL:  n.URL,
		SourceFile: file,
		SourceURL:  src,
		Past:       n.ExamDate < today,
	}
}

// LookupResult 是一次学号或姓名查询的结果。
// LookupResult 是一次座位查询的结果。
type LookupResult struct {
	Query string          `json:"query"`
	Count int             `json:"count"`
	Hits  []model.SeatHit `json:"hits"`
}

// Lookup 按学号查询座位。学号大小写不敏感，只收学号，不收姓名。
func (s *Store) Lookup(sid string) LookupResult {
	sid = strings.TrimSpace(sid)
	res := LookupResult{Query: sid, Hits: []model.SeatHit{}}
	if sid == "" {
		return res
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, h := range s.bySID[strings.ToUpper(sid)] {
		res.Hits = append(res.Hits, s.toHit(h))
	}
	// 未考的排在前面，同组按时间升序
	sort.SliceStable(res.Hits, func(i, j int) bool {
		a, b := res.Hits[i], res.Hits[j]
		if a.Past != b.Past {
			return !a.Past
		}
		return (a.ExamDate + a.ExamStart) < (b.ExamDate + b.ExamStart)
	})
	res.Count = len(res.Hits)
	return res
}

// ExamSummary 是考试列表里的一条。
type ExamSummary struct {
	ID         string `json:"id"`
	Course     string `json:"course"`
	ExamDate   string `json:"exam_date"`
	ExamStart  string `json:"exam_start"`
	ExamEnd    string `json:"exam_end"`
	Location   string `json:"location"`
	Term       string `json:"term,omitempty"`
	Seats      int    `json:"seats"`
	Rooms      int    `json:"rooms"`
	SourceFile string `json:"source_file,omitempty"`
	// SourceURL 是签到单原文在上游的地址，可直接下载，不经过本服务。
	// source_file 是本地副本的键，只有 serve_source_files 打开时才能用。
	SourceURL   string `json:"source_url,omitempty"`
	NoticeURL   string `json:"notice_url"`
	NoticeTitle string `json:"notice_title"`
	Past        bool   `json:"past"`
}

// Exams 返回有座位数据的考试，按日期升序，未考的在前。
func (s *Store) Exams() []ExamSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	today := time.Now().Format("2006-01-02")
	var out []ExamSummary
	for i := range s.payload.Items {
		n := &s.payload.Items[i]
		if n.Roster == nil || n.ExamDate == "" {
			continue
		}
		out = append(out, ExamSummary{
			ID:          n.ID,
			Course:      n.Course,
			ExamDate:    n.ExamDate,
			ExamStart:   n.ExamStart,
			ExamEnd:     n.ExamEnd,
			Location:    n.Location,
			Term:        n.Term,
			Seats:       n.Roster.Seats,
			Rooms:       len(n.Roster.Groups),
			SourceFile:  n.Roster.FileKey,
			SourceURL:   n.Roster.SourceURL,
			NoticeURL:   n.URL,
			NoticeTitle: n.Title,
			Past:        n.ExamDate < today,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Past != out[j].Past {
			return !out[i].Past
		}
		return (out[i].ExamDate + out[i].ExamStart) < (out[j].ExamDate + out[j].ExamStart)
	})
	return out
}

// Notice 按 ID 取一条通知。
func (s *Store) Notice(id string) (*model.Notice, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, ok := s.byID[id]
	return n, ok
}

// NoticeQuery 是通知列表的过滤条件。
type NoticeQuery struct {
	Category string
	Column   string
	Keyword  string
	Limit    int
	Offset   int
}

// Notices 返回过滤后的通知列表与各分类计数。
func (s *Store) Notices(q NoticeQuery) ([]model.Notice, int, map[string]int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	counts := map[string]int{}
	var matched []model.Notice
	kw := strings.ToLower(q.Keyword)
	for i := range s.payload.Items {
		n := s.payload.Items[i]
		counts[n.Category]++
		if q.Category != "" && q.Category != "全部" && n.Category != q.Category {
			continue
		}
		if q.Column != "" && q.Column != "全部" && n.Column != q.Column {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(n.Title), kw) {
			continue
		}
		// 列表和单条通知都不带逐人名单，只保留座位总数，避免响应体积失控
		seats := 0
		if n.Roster != nil {
			seats = n.Roster.Seats
		}
		n.Text = ""
		n.Roster = nil
		n.SeatCount = seats
		matched = append(matched, n)
	}
	total := len(matched)
	if q.Offset > 0 {
		if q.Offset >= len(matched) {
			matched = nil
		} else {
			matched = matched[q.Offset:]
		}
	}
	if q.Limit > 0 && len(matched) > q.Limit {
		matched = matched[:q.Limit]
	}
	if matched == nil {
		matched = []model.Notice{}
	}
	return matched, total, counts
}

// FilePath 返回源文件的本地绝对路径。
func (s *Store) FilePath(key string) (string, bool) {
	if key == "" || strings.ContainsAny(key, `/\`) {
		return "", false
	}
	p := filepath.Join(s.dataDir, "files", key+".xlsx")
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// All 返回全部通知（内部使用，比如热更新前的快照）。
func (s *Store) All() []model.Notice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.payload.Items
}

// NewEmpty 返回一个空索引，用于首次启动还没有数据文件的情况。
func NewEmpty(dataDir string) *Store {
	s := &Store{dataDir: dataDir}
	s.apply(&model.Payload{Items: []model.Notice{}})
	return s
}
