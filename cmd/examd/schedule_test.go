package main

import (
	"testing"
	"time"

	"exam-notice/internal/config"
)

func cfg() config.Crawl {
	return config.Crawl{IntervalHours: 2, WindowStart: 7, WindowEnd: 17}
}

func mk(y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, time.Local)
}

func TestSlots(t *testing.T) {
	got := slots(cfg())
	want := []int{7, 9, 11, 13, 15, 17}
	if len(got) != len(want) {
		t.Fatalf("slots = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("slots = %v, want %v", got, want)
		}
	}
}

func TestSlotsFallback(t *testing.T) {
	got := slots(config.Crawl{IntervalHours: 2, WindowStart: 18, WindowEnd: 6})
	want := []int{7, 9, 11, 13, 15, 17}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("非法时段未回退：%v", got)
		}
	}
}

func TestNextRun(t *testing.T) {
	cases := []struct {
		now  time.Time
		want time.Time
	}{
		{mk(2026, 12, 8, 6, 0), mk(2026, 12, 8, 7, 0)},
		{mk(2026, 12, 8, 7, 0), mk(2026, 12, 8, 9, 0)},
		{mk(2026, 12, 8, 8, 30), mk(2026, 12, 8, 9, 0)},
		{mk(2026, 12, 8, 12, 0), mk(2026, 12, 8, 13, 0)},
		{mk(2026, 12, 8, 16, 59), mk(2026, 12, 8, 17, 0)},
		{mk(2026, 12, 8, 17, 0), mk(2026, 12, 9, 7, 0)},
		{mk(2026, 12, 8, 23, 30), mk(2026, 12, 9, 7, 0)},
		{mk(2026, 12, 31, 20, 0), mk(2027, 1, 1, 7, 0)},
	}
	for _, c := range cases {
		if got := nextRun(c.now, cfg()); !got.Equal(c.want) {
			t.Errorf("nextRun(%s) = %s, want %s", c.now.Format("01-02 15:04"), got.Format("01-02 15:04"), c.want.Format("01-02 15:04"))
		}
	}
}

func TestLastRun(t *testing.T) {
	cases := []struct {
		now  time.Time
		want time.Time
	}{
		{mk(2026, 12, 8, 6, 0), mk(2026, 12, 7, 17, 0)},
		{mk(2026, 12, 8, 7, 0), mk(2026, 12, 8, 7, 0)},
		{mk(2026, 12, 8, 8, 0), mk(2026, 12, 8, 7, 0)},
		{mk(2026, 12, 8, 12, 0), mk(2026, 12, 8, 11, 0)},
		{mk(2026, 12, 8, 18, 0), mk(2026, 12, 8, 17, 0)},
	}
	for _, c := range cases {
		if got := lastRun(c.now, cfg()); !got.Equal(c.want) {
			t.Errorf("lastRun(%s) = %s, want %s", c.now.Format("01-02 15:04"), got.Format("01-02 15:04"), c.want.Format("01-02 15:04"))
		}
	}
}

func TestStale(t *testing.T) {
	now := mk(2026, 12, 8, 10, 30)
	// 最近时刻是 09:00，数据在 09:05 生成，不算过期
	if stale("2026-12-08 09:05:00", cfg(), now) {
		t.Error("09:05 生成的数据在 10:30 不应判为过期")
	}
	// 数据停在昨天 17:00，已经跨过今天 09:00
	if !stale("2026-12-07 17:00:00", cfg(), now) {
		t.Error("昨天 17:00 的数据应判为过期")
	}
	// 空时间视为过期
	if !stale("", cfg(), now) {
		t.Error("空生成时间应判为过期")
	}
}

func TestPlanText(t *testing.T) {
	if got := planText(cfg()); got != "每日 07:00 09:00 11:00 13:00 15:00 17:00 共 6 次" {
		t.Errorf("planText = %q", got)
	}
	if got := planText(config.Crawl{IntervalHours: 0}); got != "仅手动抓取" {
		t.Errorf("planText = %q", got)
	}
}
