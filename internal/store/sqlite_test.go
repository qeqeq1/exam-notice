package store

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"exam-notice/internal/model"
)

// sqliteFixture 造一份小数据集，覆盖这些容易分歧的情形：
// 同一学号出现两次、学号小写、姓名为空、有签到单与无签到单的考试、无考试属性
// 的普通通知，以及正文与附件、考场范围。
func sqliteFixture() *model.Payload {
	roster := &model.Roster{
		SourceURL:  "https://gs.example.edu.cn/a.xlsx",
		SourceName: "签到单.xlsx",
		FileKey:    "abc123",
		Seats:      3,
		SheetStart: "08:20",
		SheetEnd:   "10:00",
		Groups: []model.SeatGroup{
			{
				RoomNo:  "1",
				Room:    "第一教学楼101",
				Teacher: "张三",
				People: []model.Seat{
					{Seat: "1", SID: "202401010001", Name: "潘祥荣", Klass: "1班"},
					{Seat: "2", SID: "202401010002", Name: "", Klass: "1班"},
				},
			},
			{
				RoomNo:  "2",
				Room:    "第一教学楼102",
				Teacher: "李四",
				People: []model.Seat{
					// 与上面同一个学号，但写成小写字母，用于验证按学号去重与大小写不敏感。
					{Seat: "3", SID: "abc202401010001", Name: "潘祥荣", Klass: "1班"},
				},
			},
		},
	}
	items := []model.Notice{
		{
			ID:        "n1",
			Path:      "/n1/page.htm",
			URL:       "https://gs.example.edu.cn/n1/page.htm",
			Title:     "高等动力学考试安排",
			Date:      "2026-12-03",
			Column:    "通知公告",
			Category:  "考试安排",
			Status:    "已发布",
			Term:      "2026-2027-1",
			IsExam:    true,
			Course:    "高等动力学",
			ExamDate:  "2026-12-10",
			ExamStart: "08:20",
			ExamEnd:   "10:00",
			Location:  "第一教学楼",
			Text:      "考试安排正文",
			Attachments: []model.Attachment{
				{Name: "签到单.xlsx", URL: "https://gs.example.edu.cn/a.xlsx", Ext: "xlsx"},
			},
			Rooms: []model.RoomRange{
				{RoomNo: "1", Room: "第一教学楼101", SIDStart: "202401010001", Count: "2", Teacher: "张三"},
			},
			Roster: roster,
		},
		{
			ID:        "n2",
			Title:     "考试安排（无签到单）",
			Date:      "2026-12-04",
			Column:    "通知公告",
			Category:  "考试安排",
			Status:    "已发布",
			IsExam:    true,
			Course:    "矩阵论",
			ExamDate:  "2026-12-20",
			ExamStart: "14:00",
			ExamEnd:   "16:00",
			Location:  "第二教学楼",
		},
		{
			ID:       "n3",
			Title:    "关于选课的通知",
			Date:     "2026-12-01",
			Column:   "通知公告",
			Category: "培养工作",
			Status:   "已发布",
			Text:     "选课通知正文",
		},
	}
	return &model.Payload{
		GeneratedAt: "2026-12-08 07:00:04",
		Source:      "https://gs.example.edu.cn/tzgg/list.htm",
		Total:       len(items),
		ExamCount:   2,
		SeatTotal:   3,
		Items:       items,
	}
}

func dump(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	return string(raw)
}

// newPair 用同一份数据建两个后端，方便逐项对比。
func newPair(t *testing.T, p *model.Payload) (Backend, Backend) {
	t.Helper()
	dir := t.TempDir()
	mem := NewEmpty(dir)
	mem.Replace(p)

	sq, err := OpenSQLite(filepath.Join(dir, "examd.db"), dir)
	if err != nil {
		t.Fatalf("打开 SQLite 失败：%v", err)
	}
	t.Cleanup(func() { sq.Close() })
	sq.Replace(p)
	return mem, sq
}

func TestSQLiteMatchesMemoryBackend(t *testing.T) {
	p := sqliteFixture()
	mem, sq := newPair(t, p)

	if got, want := dump(t, sq.Stats()), dump(t, mem.Stats()); got != want {
		t.Errorf("摘要不一致\n内存  %s\nSQLite %s", want, got)
	}
	if got, want := sq.GeneratedAt(), mem.GeneratedAt(); got != want {
		t.Errorf("数据时间不一致：内存 %q，SQLite %q", want, got)
	}

	if got, want := dump(t, sq.Exams()), dump(t, mem.Exams()); got != want {
		t.Errorf("考试清单不一致\n内存  %s\nSQLite %s", want, got)
	}

	for _, q := range []NoticeQuery{
		{},
		{Category: "考试安排"},
		{Category: "全部"},
		{Column: "通知公告"},
		{Keyword: "矩阵"},
		{Keyword: "XLSX"},
		{Limit: 1},
		{Offset: 1},
		{Offset: 9},
		{Category: "考试安排", Limit: 1, Offset: 1},
	} {
		gotN, gotTotal, gotCounts := sq.Notices(q)
		wantN, wantTotal, wantCounts := mem.Notices(q)
		if got, want := dump(t, gotN), dump(t, wantN); got != want {
			t.Errorf("列表不一致 %+v\n内存  %s\nSQLite %s", q, want, got)
		}
		if gotTotal != wantTotal {
			t.Errorf("列表总数不一致 %+v：内存 %d，SQLite %d", q, wantTotal, gotTotal)
		}
		if got, want := dump(t, gotCounts), dump(t, wantCounts); got != want {
			t.Errorf("分类计数不一致 %+v：内存 %s，SQLite %s", q, want, got)
		}
	}

	for _, id := range []string{"n1", "n2", "n3", "不存在"} {
		gotN, gotOK := sq.Notice(id)
		wantN, wantOK := mem.Notice(id)
		if gotOK != wantOK {
			t.Errorf("详情存在性不一致 %s：内存 %v，SQLite %v", id, wantOK, gotOK)
		}
		if got, want := dump(t, gotN), dump(t, wantN); got != want {
			t.Errorf("详情不一致 %s\n内存  %s\nSQLite %s", id, want, got)
		}
	}

	for _, q := range []string{"202401010001", "abc202401010001", "潘祥荣", "查无此人"} {
		if got, want := dump(t, sq.Lookup(q)), dump(t, mem.Lookup(q)); got != want {
			t.Errorf("座位查询不一致 %q\n内存  %s\nSQLite %s", q, want, got)
		}
	}

	if got, want := dump(t, sq.All()), dump(t, mem.All()); got != want {
		t.Errorf("全量数据不一致\n内存  %s\nSQLite %s", want, got)
	}
}

// TestSourceURLExposed 座位结果与考试清单都要带签到单原文地址。
// 部署模式关掉了 /api/v1/files，source_file 用不了，这时只能靠 source_url。
func TestSourceURLExposed(t *testing.T) {
	p := sqliteFixture()
	mem, sq := newPair(t, p)
	const want = "https://gs.example.edu.cn/a.xlsx"

	for name, b := range map[string]Backend{"内存": mem, "SQLite": sq} {
		var got string
		for _, e := range b.Exams() {
			if e.SourceURL != "" {
				got = e.SourceURL
				break
			}
		}
		if got != want {
			t.Errorf("%s：考试清单 source_url 为 %q", name, got)
		}

		res := b.Lookup("202401010001")
		if len(res.Hits) == 0 {
			t.Fatalf("%s：座位没查到", name)
		}
		if res.Hits[0].SourceURL != want {
			t.Errorf("%s：座位结果 source_url 为 %q", name, res.Hits[0].SourceURL)
		}
	}
}

// TestSQLiteReplaceKeepsOldDataOnFailure 事务失败时不能把旧数据弄丢。
func TestSQLiteReplaceKeepsOldDataOnFailure(t *testing.T) {
	p := sqliteFixture()
	dir := t.TempDir()
	sq, err := OpenSQLite(filepath.Join(dir, "examd.db"), dir)
	if err != nil {
		t.Fatalf("打开 SQLite 失败：%v", err)
	}
	defer sq.Close()
	sq.Replace(p)

	before := dump(t, sq.Stats())
	// 主键冲突：同一次替换里出现两条相同的通知 ID，插入必然失败。
	dup := &model.Payload{GeneratedAt: "2026-12-09 07:00:00", Total: 2, Items: []model.Notice{
		p.Items[0],
		p.Items[0],
	}}
	sq.Replace(dup)

	if got := dump(t, sq.Stats()); got != before {
		t.Errorf("替换失败后摘要被改动\n之前 %s\n之后 %s", before, got)
	}
	if _, ok := sq.Notice("n1"); !ok {
		t.Error("替换失败后旧通知丢了")
	}
}
