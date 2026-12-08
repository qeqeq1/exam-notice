// Package model 定义抓取产物与接口返回的数据结构。
package model

// Attachment 是公告正文里的一个附件链接。
type Attachment struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Ext  string `json:"ext"`
}

// RoomRange 是公告正文表格里的一行考场安排，只到学号区间，不含具体座位。
type RoomRange struct {
	RoomNo   string `json:"room_no"`
	Room     string `json:"room"`
	SIDStart string `json:"sid_start,omitempty"`
	SIDEnd   string `json:"sid_end,omitempty"`
	Klass    string `json:"klass,omitempty"`
	Count    string `json:"count,omitempty"`
	Teacher  string `json:"teacher,omitempty"`
}

// Seat 是签到单解析出的一个座位记录。
type Seat struct {
	Seat  string `json:"seat"`
	SID   string `json:"sid"`
	Name  string `json:"name"`
	Klass string `json:"klass,omitempty"`
}

// SeatGroup 是同考场的座位集合。
type SeatGroup struct {
	RoomNo  string `json:"room_no"`
	Room    string `json:"room"`
	Teacher string `json:"teacher,omitempty"`
	People  []Seat `json:"people"`
}

// Roster 是一场考试的签到单整体信息。
type Roster struct {
	SourceURL  string      `json:"source_url"`
	SourceName string      `json:"source_name"`
	FileKey    string      `json:"file_key"`
	Seats      int         `json:"seats"`
	SheetStart string      `json:"sheet_start,omitempty"`
	SheetEnd   string      `json:"sheet_end,omitempty"`
	Groups     []SeatGroup `json:"groups"`
}

// Notice 是一条通知公告。
type Notice struct {
	ID          string       `json:"id"`
	Path        string       `json:"path"`
	URL         string       `json:"url"`
	Title       string       `json:"title"`
	Date        string       `json:"date"`
	Column      string       `json:"column"`
	Category    string       `json:"category"`
	Status      string       `json:"status"`
	Term        string       `json:"term,omitempty"`
	IsExam      bool         `json:"is_exam"`
	Course      string       `json:"course,omitempty"`
	ExamDate    string       `json:"exam_date,omitempty"`
	ExamStart   string       `json:"exam_start,omitempty"`
	ExamEnd     string       `json:"exam_end,omitempty"`
	Location    string       `json:"location,omitempty"`
	Text        string       `json:"text,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Rooms       []RoomRange  `json:"rooms,omitempty"`
	Roster      *Roster      `json:"roster,omitempty"`
	// SeatCount 只在列表接口里填充，表示该通知有签到单时的座位总数。
	SeatCount int `json:"seat_count,omitempty"`
}

// Payload 是落盘的整体数据文件。
type Payload struct {
	GeneratedAt string   `json:"generated_at"`
	Source      string   `json:"source"`
	Total       int      `json:"total"`
	ExamCount   int      `json:"exams"`
	SeatTotal   int      `json:"seats"`
	Items       []Notice `json:"items"`
}

// SeatHit 是一次座位查询命中的单条结果，把考生、考场与考试信息拼在一起。
type SeatHit struct {
	Course     string `json:"course"`
	ExamDate   string `json:"exam_date"`
	ExamStart  string `json:"exam_start"`
	ExamEnd    string `json:"exam_end"`
	Location   string `json:"location"`
	RoomNo     string `json:"room_no"`
	Room       string `json:"room"`
	Seat       string `json:"seat"`
	SID        string `json:"sid"`
	Name       string `json:"name"`
	Klass      string `json:"klass,omitempty"`
	Teacher    string `json:"teacher,omitempty"`
	NoticeID   string `json:"notice_id"`
	NoticeURL  string `json:"notice_url"`
	SourceFile string `json:"source_file"`
	// SourceURL 是签到单原文在上游的地址，可直接下载，不经过本服务。
	SourceURL string `json:"source_url,omitempty"`
	Past      bool   `json:"past"`
}
