// Package jobs 记录抓取任务的历史，供管理接口展示进度与失败次数。
//
// 只保存最近若干次，进程重启即清空；持久的结果在 data/notices.json 里。
package jobs

import (
	"sync"
	"time"

	"exam-notice/internal/model"
)

// Run 是一次抓取记录。
type Run struct {
	ID        string `json:"id"`
	Trigger   string `json:"trigger"`
	StartAt   string `json:"start_at"`
	EndAt     string `json:"end_at,omitempty"`
	Running   bool   `json:"running"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Notices   int    `json:"notices"`
	Exams     int    `json:"exams"`
	Seats     int    `json:"seats"`
	ElapsedMS int64  `json:"elapsed_ms"`

	// 以下字段是进行中的进度，结束后保留最后一次取值。
	// Stage 是当前阶段，Done 与 Total 是该阶段已完成的条目数与总数。
	Stage   string `json:"stage,omitempty"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current,omitempty"`
	// ETASeconds 是按当前阶段已完成比例推算的剩余秒数，样本不足时为 0。
	ETASeconds int64 `json:"eta_seconds"`

	// stageAt 是当前阶段的开始时刻。算剩余时间只能拿本阶段的速度，
	// 把探页阶段的耗时摊到翻页条目上会估出两倍多。
	stageAt time.Time `json:"-"`
}

// Journal 是任务历史。并发安全。
type Journal struct {
	mu   sync.Mutex
	max  int
	seq  int
	cur  *Run
	last []Run
}

// New 构造历史记录，max 是最多保留的条数。
func New(max int) *Journal {
	if max <= 0 {
		max = 20
	}
	return &Journal{max: max}
}

// Start 登记一次开始，返回记录指针，结束后交给 Finish。
func (j *Journal) Start(trigger string) *Run {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	r := &Run{
		ID:      time.Now().Format("20060102-150405") + "-" + itoa(j.seq%100),
		Trigger: trigger,
		StartAt: time.Now().Format("2006-01-02 15:04:05"),
		Running: true,
		stageAt: time.Now(),
	}
	j.cur = r
	return r
}

// Finish 结束一次记录。err 非空表示失败。
func (j *Journal) Finish(r *Run, p *model.Payload, err error) {
	if r == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	r.Running = false
	r.EndAt = time.Now().Format("2006-01-02 15:04:05")
	r.ElapsedMS = time.Since(mustParse(r.StartAt)).Milliseconds()
	j.cur = nil
	if err != nil {
		r.OK = false
		r.Error = err.Error()
		r.Stage = "失败"
	} else {
		r.OK = true
		r.Stage = "完成"
		r.Done = r.Total
		if p != nil {
			r.Notices = p.Total
			r.Exams = p.ExamCount
			r.Seats = p.SeatTotal
		}
	}
	j.last = append([]Run{*r}, j.last...)
	if len(j.last) > j.max {
		j.last = j.last[:j.max]
	}
}

// Progress 更新进行中任务的进度。r 不是当前任务时忽略，避免旧任务覆盖新任务。
// done 与 total 是当前阶段的计数，total 为 0 表示该阶段没有可报的进度。
func (j *Journal) Progress(r *Run, stage string, done, total int, current string) {
	if r == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cur != r {
		return
	}
	if stage != r.Stage || r.stageAt.IsZero() {
		r.stageAt = time.Now()
	}
	r.Stage = stage
	r.Done = done
	r.Total = total
	r.Current = current
	r.ETASeconds = estimate(r.stageAt, done, total)
}

// estimate 按本阶段已完成比例推算剩余秒数。请求间隔是固定的，两个样本就够估，
// 但样本太少时一次慢请求会把结果拉得很大，因此还是要求至少完成两条。
func estimate(since time.Time, done, total int) int64 {
	if done < 2 || total <= 0 || done >= total || since.IsZero() {
		return 0
	}
	spent := time.Since(since).Seconds()
	if spent <= 0 {
		return 0
	}
	left := spent / float64(done) * float64(total-done)
	if left < 0 {
		return 0
	}
	return int64(left)
}

// Snapshot 返回当前进行中的任务与历史。
func (j *Journal) Snapshot() (*Run, []Run) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var cur *Run
	if j.cur != nil {
		c := *j.cur
		c.ElapsedMS = time.Since(mustParse(c.StartAt)).Milliseconds()
		c.ETASeconds = estimate(c.stageAt, c.Done, c.Total)
		cur = &c
	}
	out := make([]Run, len(j.last))
	copy(out, j.last)
	return cur, out
}

// ConsecutiveFailures 返回最近连续失败的次数，用于判断服务是否已经抓不到数据。
func (j *Journal) ConsecutiveFailures() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, r := range j.last {
		if r.OK {
			break
		}
		n++
	}
	return n
}

// LastSuccess 返回最近一次成功的记录时间。
func (j *Journal) LastSuccess() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, r := range j.last {
		if r.OK {
			return r.EndAt
		}
	}
	return ""
}

func mustParse(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		return time.Now()
	}
	return t
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
