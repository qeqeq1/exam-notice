package main

import (
	"errors"
	"sync/atomic"

	"exam-notice/internal/config"
	"exam-notice/internal/crawl"
	"exam-notice/internal/jobs"
	"exam-notice/internal/logx"
	"exam-notice/internal/model"
	"exam-notice/internal/store"
)

// errBusy 表示已有一次抓取在跑。抓取是串行的，避免两路同时写 data 目录。
var errBusy = errors.New("已有抓取任务在执行，请等待完成")

// crawler 把抓取、数据热替换与任务记录绑在一起。
// 计划调度与管理接口都走这里，历史记录才是完整的。
type crawler struct {
	cfg     config.Config
	runner  *crawl.Runner
	st      store.Backend
	journal *jobs.Journal
	busy    atomic.Bool
}

func newCrawler(cfg config.Config, st store.Backend, j *jobs.Journal) *crawler {
	return &crawler{cfg: cfg, runner: crawl.NewRunner(cfg), st: st, journal: j}
}

// once 同步抓取一次，供启动补抓与计划任务使用。
func (c *crawler) once(trigger string) {
	if _, err := c.Sync(trigger); err != nil && !errors.Is(err, errBusy) {
		logx.Error("抓取失败：%v", err)
	}
}

// Settings 返回当前抓取参数。
func (c *crawler) Settings() (rate, cold, workers int) {
	return c.cfg.Crawl.PoliteDelayMS, c.cfg.Crawl.ColdStartDelayMS, int(c.runner.Workers.Load())
}

// ApplySettings 更新抓取参数。三项都立即生效，不需要重启进程。
//
// 间隔由 Fetcher 内部的节拍器持有，改完只影响后续请求；并发数放原子变量，
// 抓取协程在进入详情页时读一次，正在跑的那一批协程不受影响。
func (c *crawler) ApplySettings(rate, cold, workers int) {
	c.cfg.Crawl.PoliteDelayMS = rate
	c.cfg.Crawl.ColdStartDelayMS = cold
	c.cfg.Crawl.Workers = workers
	c.runner.Cfg.Crawl.PoliteDelayMS = rate
	c.runner.Cfg.Crawl.ColdStartDelayMS = cold
	c.runner.Cfg.Crawl.Workers = workers
	c.runner.Workers.Store(int32(workers))
	c.runner.ApplyDelay()
}

// Sync 同步抓取，返回新的数据集。
func (c *crawler) Sync(trigger string) (*model.Payload, error) {
	if !c.busy.CompareAndSwap(false, true) {
		return nil, errBusy
	}
	defer c.busy.Store(false)
	return c.exec(c.journal.Start(trigger))
}

// exec 跑一次完整抓取并把过程写进任务记录。调用方必须已占用 busy。
func (c *crawler) exec(run *jobs.Run) (*model.Payload, error) {
	// 抓取过程只在当前协程里串行，进度回调可以直接写任务记录。
	c.runner.Report = func(p crawl.Progress) {
		c.journal.Progress(run, p.Stage, p.Done, p.Total, p.Current)
	}
	defer func() { c.runner.Report = nil }()

	p, err := c.runner.Run(0, true)
	if err == nil {
		// 替换数据集这一步在读库时也可能耗时，单独报一个阶段，
		// 否则界面会停在「签到单 6/6」上看不出还在干活。
		// 沿用上一阶段的条目数，进度条保持满格，不回跳。
		c.journal.Progress(run, "写入数据集", run.Done, run.Total, "替换内存索引")
		c.st.Replace(p)
	}
	c.journal.Finish(run, p, err)
	return p, err
}

// Async 后台抓取，立即返回任务记录供前端轮询。
func (c *crawler) Async(trigger string) (*jobs.Run, error) {
	if !c.busy.CompareAndSwap(false, true) {
		return nil, errBusy
	}
	run := c.journal.Start(trigger)
	go func() {
		defer c.busy.Store(false)
		p, err := c.exec(run)
		if err != nil {
			logx.Error("抓取失败：%v", err)
			return
		}
		logx.Info("数据已更新：%d 条通知，%d 条座位", p.Total, p.SeatTotal)
	}()
	return run, nil
}
