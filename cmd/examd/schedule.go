package main

import (
	"fmt"
	"time"

	"exam-notice/internal/config"
	"exam-notice/internal/logx"
)

// slots 返回一天之内的抓取时刻，从 window_start 起每 interval 小时一次，不超过 window_end。
func slots(c config.Crawl) []int {
	step := c.IntervalHours
	if step <= 0 {
		step = 2
	}
	start, end := c.WindowStart, c.WindowEnd
	if start < 0 || start > 23 || end < 0 || end > 23 || start > end {
		start, end = 7, 17
	}
	var out []int
	for h := start; h <= end; h += step {
		out = append(out, h)
	}
	return out
}

func at(day time.Time, hour int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, day.Location())
}

// nextRun 返回严格晚于 now 的下一个抓取时刻，跨天时取次日第一个时刻。
func nextRun(now time.Time, c config.Crawl) time.Time {
	for _, h := range slots(c) {
		if t := at(now, h); t.After(now) {
			return t
		}
	}
	next := now.AddDate(0, 0, 1)
	return at(next, slots(c)[0])
}

// lastRun 返回不晚于 now 的最近一个抓取时刻，用于判断启动时数据是否过期。
func lastRun(now time.Time, c config.Crawl) time.Time {
	hs := slots(c)
	for i := len(hs) - 1; i >= 0; i-- {
		if t := at(now, hs[i]); !t.After(now) {
			return t
		}
	}
	prev := now.AddDate(0, 0, -1)
	return at(prev, hs[len(hs)-1])
}

// stale 判断数据是否比最近一个抓取时刻更旧。
// 抓取完成后到下一个时刻之前重启，不会重复抓取。
func stale(generatedAt string, c config.Crawl, now time.Time) bool {
	if generatedAt == "" {
		return true
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", generatedAt, time.Local)
	if err != nil {
		return true
	}
	return t.Before(lastRun(now, c))
}

// schedule 按时段调度抓取。窗口外不发请求，窗口内每个时刻抓一次。
func schedule(cfg config.Config, c *crawler) {
	if stale(c.st.GeneratedAt(), cfg.Crawl, time.Now()) {
		logx.Step("数据早于最近一次计划抓取时刻，立即抓取")
		c.once("启动补抓")
	}
	for {
		next := nextRun(time.Now(), cfg.Crawl)
		wait := time.Until(next)
		if wait < time.Second {
			wait = time.Second
		}
		logx.Info("下次抓取 %s，还有 %s", next.Format("01-02 15:04"), humanWait(wait))
		timer := time.NewTimer(wait)
		<-timer.C
		logx.Step("到达计划时刻 %s，开始抓取", next.Format("2006-01-02 15:04"))
		c.once("计划")
	}
}

// planText 把抓取计划写成一句可以直接读的话。
func planText(c config.Crawl) string {
	if c.IntervalHours <= 0 {
		return "仅手动抓取"
	}
	hs := slots(c)
	times := make([]string, 0, len(hs))
	for _, h := range hs {
		times = append(times, fmt.Sprintf("%02d:00", h))
	}
	return fmt.Sprintf("每日 %s 共 %d 次", joinTimes(times), len(times))
}

func joinTimes(items []string) string {
	switch len(items) {
	case 0:
		return "-"
	case 1:
		return items[0]
	}
	out := items[0]
	for _, s := range items[1:] {
		out += " " + s
	}
	return out
}

// humanWait 把等待时长写成小时与分钟，便于看日志。
func humanWait(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if h == 0 {
		return fmt.Sprintf("%d 分钟", m)
	}
	if m == 0 {
		return fmt.Sprintf("%d 小时", h)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", h, m)
}
