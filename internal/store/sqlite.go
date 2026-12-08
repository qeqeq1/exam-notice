package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"exam-notice/internal/model"
	"exam-notice/internal/sqlitedb"
)

// schema 是 SQLite 后端的表结构。
//
// 座位表额外存一份大写的 sid_key，因为查询按学号精确匹配，直接对 sid 做
// upper() 会让索引失效。附件与考场范围按 notification 拆分，列表接口不读。
const schema = `
CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT
);
CREATE TABLE IF NOT EXISTS notices (
	id                  TEXT PRIMARY KEY,
	path                TEXT,
	url                 TEXT,
	title               TEXT,
	date                TEXT,
	column_name         TEXT,
	category            TEXT,
	status              TEXT,
	term                TEXT,
	is_exam             INTEGER,
	course              TEXT,
	exam_date           TEXT,
	exam_start          TEXT,
	exam_end            TEXT,
	location            TEXT,
	content             TEXT,
	roster_source_url   TEXT,
	roster_source_name  TEXT,
	roster_file_key     TEXT,
	roster_seats        INTEGER,
	roster_sheet_start  TEXT,
	roster_sheet_end    TEXT,
	room_count          INTEGER,
	ord                 INTEGER
);
CREATE INDEX IF NOT EXISTS idx_notices_order ON notices(ord);
CREATE INDEX IF NOT EXISTS idx_notices_cat   ON notices(category);
CREATE TABLE IF NOT EXISTS attachments (
	notice_id TEXT,
	ord       INTEGER,
	name      TEXT,
	url       TEXT,
	ext       TEXT,
	PRIMARY KEY (notice_id, ord)
);
CREATE TABLE IF NOT EXISTS rooms (
	notice_id TEXT,
	ord       INTEGER,
	room_no   TEXT,
	room      TEXT,
	sid_start TEXT,
	sid_end   TEXT,
	klass     TEXT,
	cnt       TEXT,
	teacher   TEXT,
	PRIMARY KEY (notice_id, ord)
);
CREATE TABLE IF NOT EXISTS seats (
	notice_id TEXT,
	ord       INTEGER,
	room_no   TEXT,
	room      TEXT,
	teacher   TEXT,
	seat      TEXT,
	sid       TEXT,
	sid_key   TEXT,
	name      TEXT,
	klass     TEXT,
	PRIMARY KEY (notice_id, ord)
);
CREATE INDEX IF NOT EXISTS idx_seats_sid    ON seats(sid_key);
CREATE INDEX IF NOT EXISTS idx_seats_name   ON seats(name);
CREATE INDEX IF NOT EXISTS idx_seats_notice ON seats(notice_id);
`

// SQLite 是 SQLite 后端。写入整体替换，读走 SQL。
type SQLite struct {
	db      *sql.DB
	dataDir string
	// mu 让 Replace 与查询互斥。SQLite 自己有页级锁，但整体替换期间
	// 会出现中间状态，应用层加锁更简单也更稳。
	mu sync.RWMutex
}

var _ Backend = (*SQLite)(nil)

// OpenSQLite 打开或新建数据库，缺表时建表。
func OpenSQLite(dbPath, dataDir string) (*SQLite, error) {
	db, err := sqlitedb.Open(dbPath)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("建表失败: %w", err)
	}
	// 旧库缺列时补上，避免必须重新导入才能跑新版本。
	for _, c := range []struct{ name, typ string }{
		{"room_count", "INTEGER"},
		{"ord", "INTEGER"},
	} {
		if err := ensureColumn(db, "notices", c.name, c.typ); err != nil {
			db.Close()
			return nil, fmt.Errorf("升级表结构失败: %w", err)
		}
	}
	if err := backfillNoticeColumns(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("回填通知列失败: %w", err)
	}
	s := &SQLite{db: db, dataDir: dataDir}
	// 旧库没有摘要行时补一行。摘要随数据一起写库，读接口只要取一行。
	if err := ensureStats(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("读取数据摘要失败: %w", err)
	}
	return s, nil
}

// rowQuerier 抽出一行查询的公共部分，让 *sql.DB 与 *sql.Tx 都能用。
type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// ensureColumn 在表里缺列时补一列。SQLite 没有 IF NOT EXISTS 形式的加列，
// 只能先查 pragma_table_info。
func ensureColumn(db *sql.DB, table, column, typ string) error {
	rows, err := db.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if strings.EqualFold(name, column) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + typ)
	return err
}

// backfillNoticeColumns 给旧库补派生列。新库写入时已经算好，不会走到这里。
func backfillNoticeColumns(db *sql.DB) error {
	var missing int
	if err := db.QueryRow("SELECT count(*) FROM notices WHERE room_count IS NULL").Scan(&missing); err != nil {
		return err
	}
	if missing > 0 {
		if _, err := db.Exec(`UPDATE notices SET room_count = (
				SELECT count(*) FROM (SELECT DISTINCT room_no FROM seats WHERE seats.notice_id = notices.id))
			WHERE room_count IS NULL`); err != nil {
			return err
		}
	}
	// 序号按 rowid 补，等价于旧的插入顺序，列表分页才不会跳条。
	_, err := db.Exec(`UPDATE notices SET ord = (
			SELECT count(*) FROM notices AS n2 WHERE n2.rowid < notices.rowid)
		WHERE ord IS NULL`)
	return err
}

// 摘要存在 meta 表的一行里，值是 Stats 的 JSON。放在库里而不是进程内存，
// 是为了让另一个进程执行 import 之后，运行中的服务立刻读到新数字。
const statsKey = "stats"

// statsFromPayload 按内存后端同一口径从抓取结果算摘要：学号与姓名各建一次
// 集合，空姓名不计入姓名数。
func statsFromPayload(p *model.Payload) Stats {
	st := Stats{
		GeneratedAt: p.GeneratedAt,
		Notices:     p.Total,
		Exams:       p.ExamCount,
		Seats:       p.SeatTotal,
	}
	sids := make(map[string]struct{}, p.SeatTotal)
	names := make(map[string]struct{}, p.SeatTotal)
	for i := range p.Items {
		n := &p.Items[i]
		if n.Roster == nil {
			continue
		}
		st.WithRoster++
		for gi := range n.Roster.Groups {
			for _, sp := range n.Roster.Groups[gi].People {
				sids[strings.ToUpper(sp.SID)] = struct{}{}
				if sp.Name != "" {
					names[sp.Name] = struct{}{}
				}
			}
		}
	}
	st.Students = len(sids)
	st.Names = len(names)
	return st
}

// ensureStats 给旧库补摘要行。新库在 Replace 时已经写好，不会走到这里。
func ensureStats(db *sql.DB) error {
	var raw string
	err := db.QueryRow("SELECT coalesce(value,'') FROM meta WHERE key=?", statsKey).Scan(&raw)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if raw != "" {
		return nil
	}
	// 旧库没有抓取结果可用，只能按库里的行重算一次。
	var st Stats
	db.QueryRow("SELECT coalesce(value,'') FROM meta WHERE key='generated_at'").Scan(&st.GeneratedAt)
	db.QueryRow("SELECT coalesce(value,'0') FROM meta WHERE key='total'").Scan(&st.Notices)
	db.QueryRow("SELECT coalesce(value,'0') FROM meta WHERE key='exams'").Scan(&st.Exams)
	db.QueryRow("SELECT coalesce(value,'0') FROM meta WHERE key='seats'").Scan(&st.Seats)
	if err := db.QueryRow(`SELECT count(DISTINCT sid_key),
			(SELECT count(DISTINCT name) FROM seats WHERE name <> ''),
			(SELECT count(*) FROM notices WHERE roster_seats > 0)
		FROM seats`).Scan(&st.Students, &st.Names, &st.WithRoster); err != nil {
		return err
	}
	raw2, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO meta (key, value) VALUES (?,?) "+
		"ON CONFLICT(key) DO UPDATE SET value=excluded.value", statsKey, string(raw2))
	return err
}

// Close 关闭数据库。
func (s *SQLite) Close() error { return s.db.Close() }

// Replace 在一个事务里整体替换全部数据。
func (s *SQLite) Replace(p *model.Payload) {
	if err := s.replace(p); err != nil {
		// 替换失败时保留旧数据：事务回滚，接口继续用上一次的结果。
		fmt.Fprintf(os.Stderr, "[错误] 写入 SQLite 失败：%v\n", err)
	}
}

func (s *SQLite) replace(p *model.Payload) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, t := range []string{"seats", "rooms", "attachments", "notices", "meta"} {
		if _, err := tx.Exec("DELETE FROM " + t); err != nil {
			return err
		}
	}

	nStmt, err := tx.Prepare(`INSERT INTO notices
		(id, path, url, title, date, column_name, category, status, term, is_exam, course,
		 exam_date, exam_start, exam_end, location, content,
		 roster_source_url, roster_source_name, roster_file_key, roster_seats,
		 roster_sheet_start, roster_sheet_end, room_count, ord)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	aStmt, err := tx.Prepare(`INSERT INTO attachments (notice_id, ord, name, url, ext) VALUES (?,?,?,?,?)`)
	if err != nil {
		return err
	}
	rStmt, err := tx.Prepare(`INSERT INTO rooms
		(notice_id, ord, room_no, room, sid_start, sid_end, klass, cnt, teacher)
		VALUES (?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	sStmt, err := tx.Prepare(`INSERT INTO seats
		(notice_id, ord, room_no, room, teacher, seat, sid, sid_key, name, klass)
		VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}

	for i := range p.Items {
		n := &p.Items[i]
		seats := 0
		var srcURL, srcName, fileKey, sheetStart, sheetEnd string
		if n.Roster != nil {
			seats = n.Roster.Seats
			srcURL = n.Roster.SourceURL
			srcName = n.Roster.SourceName
			fileKey = n.Roster.FileKey
			sheetStart = n.Roster.SheetStart
			sheetEnd = n.Roster.SheetEnd
		}
		if _, err := nStmt.Exec(n.ID, n.Path, n.URL, n.Title, n.Date, n.Column, n.Category,
			n.Status, n.Term, boolInt(n.IsExam), n.Course, n.ExamDate, n.ExamStart, n.ExamEnd,
			n.Location, n.Text, srcURL, srcName, fileKey, seats, sheetStart, sheetEnd,
			roomCount(n), i); err != nil {
			return err
		}
		for ord, a := range n.Attachments {
			if _, err := aStmt.Exec(n.ID, ord, a.Name, a.URL, a.Ext); err != nil {
				return err
			}
		}
		for ord, r := range n.Rooms {
			if _, err := rStmt.Exec(n.ID, ord, r.RoomNo, r.Room, r.SIDStart, r.SIDEnd,
				r.Klass, r.Count, r.Teacher); err != nil {
				return err
			}
		}
		if n.Roster != nil {
			ord := 0
			for _, g := range n.Roster.Groups {
				for _, sp := range g.People {
					if _, err := sStmt.Exec(n.ID, ord, g.RoomNo, g.Room, g.Teacher,
						sp.Seat, sp.SID, strings.ToUpper(sp.SID), sp.Name, sp.Klass); err != nil {
						return err
					}
					ord++
				}
			}
		}
	}

	meta := map[string]string{
		"generated_at": p.GeneratedAt,
		"source":       p.Source,
		"total":        fmt.Sprint(p.Total),
		"exams":        fmt.Sprint(p.ExamCount),
		"seats":        fmt.Sprint(p.SeatTotal),
	}
	// 摘要跟着数据在同一个事务里入库，避免两个进程各算各的。
	if raw, err := json.Marshal(statsFromPayload(p)); err == nil {
		meta[statsKey] = string(raw)
	}
	for k, v := range meta {
		if _, err := tx.Exec("INSERT INTO meta (key, value) VALUES (?,?)", k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// roomCount 与内存后端的口径一致：一个分组就是一个考场。
func roomCount(n *model.Notice) int {
	if n.Roster == nil {
		return 0
	}
	return len(n.Roster.Groups)
}

// Stats 返回数据摘要。读 meta 表里的摘要行，不重算去重计数。
func (s *SQLite) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var raw string
	if err := s.db.QueryRow("SELECT coalesce(value,'') FROM meta WHERE key=?",
		statsKey).Scan(&raw); err != nil || raw == "" {
		return Stats{}
	}
	var st Stats
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return Stats{}
	}
	return st
}

// GeneratedAt 返回数据生成时间。
func (s *SQLite) GeneratedAt() string { return s.Stats().GeneratedAt }

// Exams 返回有座位数据的考试，未考的在前，同组按时间升序。
func (s *SQLite) Exams() []ExamSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.db.Query(`SELECT n.id, n.course, coalesce(n.exam_date,''), coalesce(n.exam_start,''),
			coalesce(n.exam_end,''), coalesce(n.location,''), coalesce(n.term,''),
			coalesce(n.roster_seats,0), coalesce(n.roster_file_key,''),
			coalesce(n.roster_source_url,''),
			coalesce(n.url,''), coalesce(n.title,''),
			coalesce(n.room_count,0)
		FROM notices n
		WHERE n.roster_seats > 0 AND n.exam_date IS NOT NULL AND n.exam_date <> ''`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	today := time.Now().Format("2006-01-02")
	out := []ExamSummary{}
	for rows.Next() {
		var e ExamSummary
		if err := rows.Scan(&e.ID, &e.Course, &e.ExamDate, &e.ExamStart, &e.ExamEnd,
			&e.Location, &e.Term, &e.Seats, &e.SourceFile, &e.SourceURL, &e.NoticeURL,
			&e.NoticeTitle, &e.Rooms); err != nil {
			return nil
		}
		e.Past = e.ExamDate < today
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Past != out[j].Past {
			return !out[i].Past
		}
		return (out[i].ExamDate + out[i].ExamStart) < (out[j].ExamDate + out[j].ExamStart)
	})
	return out
}

// Notice 按 ID 取一条完整通知，含附件、考场范围与签到单。
func (s *SQLite) Notice(id string) (*model.Notice, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, err := s.loadNotice(id)
	if err != nil || n == nil {
		return nil, false
	}
	return n, true
}

// loadNotice 在已持有锁的前提下读一条完整通知。
func (s *SQLite) loadNotice(id string) (*model.Notice, error) {
	var n model.Notice
	var isExam int
	var srcURL, srcName, fileKey, sheetStart, sheetEnd sql.NullString
	var seats sql.NullInt64
	err := s.db.QueryRow(`SELECT id, coalesce(path,''), coalesce(url,''), coalesce(title,''),
			coalesce(date,''), coalesce(column_name,''), coalesce(category,''), coalesce(status,''),
			coalesce(term,''), coalesce(is_exam,0), coalesce(course,''), coalesce(exam_date,''),
			coalesce(exam_start,''), coalesce(exam_end,''), coalesce(location,''), coalesce(content,''),
			roster_source_url, roster_source_name, roster_file_key, roster_seats,
			roster_sheet_start, roster_sheet_end
		FROM notices WHERE id = ?`, id).
		Scan(&n.ID, &n.Path, &n.URL, &n.Title, &n.Date, &n.Column, &n.Category, &n.Status,
			&n.Term, &isExam, &n.Course, &n.ExamDate, &n.ExamStart, &n.ExamEnd, &n.Location,
			&n.Text, &srcURL, &srcName, &fileKey, &seats, &sheetStart, &sheetEnd)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	n.IsExam = isExam == 1

	if n.Attachments, err = s.loadAttachments(id); err != nil {
		return nil, err
	}
	if n.Rooms, err = s.loadRooms(id); err != nil {
		return nil, err
	}
	if seats.Valid && seats.Int64 > 0 {
		r := &model.Roster{
			SourceURL:  srcURL.String,
			SourceName: srcName.String,
			FileKey:    fileKey.String,
			Seats:      int(seats.Int64),
			SheetStart: sheetStart.String,
			SheetEnd:   sheetEnd.String,
		}
		if r.Groups, err = s.loadSeatGroups(id); err != nil {
			return nil, err
		}
		n.Roster = r
	}
	return &n, nil
}

func (s *SQLite) loadAttachments(id string) ([]model.Attachment, error) {
	rows, err := s.db.Query(`SELECT coalesce(name,''), coalesce(url,''), coalesce(ext,'')
		FROM attachments WHERE notice_id = ? ORDER BY ord`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Attachment
	for rows.Next() {
		var a model.Attachment
		if err := rows.Scan(&a.Name, &a.URL, &a.Ext); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *SQLite) loadRooms(id string) ([]model.RoomRange, error) {
	rows, err := s.db.Query(`SELECT coalesce(room_no,''), coalesce(room,''), coalesce(sid_start,''),
			coalesce(sid_end,''), coalesce(klass,''), coalesce(cnt,''), coalesce(teacher,'')
		FROM rooms WHERE notice_id = ? ORDER BY ord`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.RoomRange
	for rows.Next() {
		var r model.RoomRange
		if err := rows.Scan(&r.RoomNo, &r.Room, &r.SIDStart, &r.SIDEnd, &r.Klass, &r.Count, &r.Teacher); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// loadSeatGroups 把逐人座位按考场归组，保持插入顺序。
func (s *SQLite) loadSeatGroups(id string) ([]model.SeatGroup, error) {
	rows, err := s.db.Query(`SELECT coalesce(room_no,''), coalesce(room,''), coalesce(teacher,''),
			coalesce(seat,''), coalesce(sid,''), coalesce(name,''), coalesce(klass,'')
		FROM seats WHERE notice_id = ? ORDER BY ord`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.SeatGroup
	idx := map[string]int{}
	for rows.Next() {
		var roomNo, room, teacher string
		var sp model.Seat
		if err := rows.Scan(&roomNo, &room, &teacher, &sp.Seat, &sp.SID, &sp.Name, &sp.Klass); err != nil {
			return nil, err
		}
		key := roomNo + "\x00" + room
		i, ok := idx[key]
		if !ok {
			out = append(out, model.SeatGroup{RoomNo: roomNo, Room: room, Teacher: teacher})
			i = len(out) - 1
			idx[key] = i
		}
		out[i].People = append(out[i].People, sp)
	}
	return out, rows.Err()
}

// Notices 返回过滤后的通知列表与各分类计数。列表不带正文与逐人名单。
func (s *SQLite) Notices(q NoticeQuery) ([]model.Notice, int, map[string]int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	counts := map[string]int{}
	if rows, err := s.db.Query(`SELECT coalesce(category,''), count(*) FROM notices GROUP BY category`); err == nil {
		for rows.Next() {
			var c string
			var n int
			if rows.Scan(&c, &n) == nil {
				counts[c] = n
			}
		}
		rows.Close()
	}

	var where []string
	var args []any
	if q.Category != "" && q.Category != "全部" {
		where = append(where, "category = ?")
		args = append(args, q.Category)
	}
	if q.Column != "" && q.Column != "全部" {
		where = append(where, "column_name = ?")
		args = append(args, q.Column)
	}
	if q.Keyword != "" {
		// 学号与英文标题的大小写不敏感只在 ASCII 范围内，中文按字节匹配，
		// 与内存实现的全量 strings.Contains 语义一致。
		where = append(where, "instr(lower(title), lower(?)) > 0")
		args = append(args, q.Keyword)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := s.db.QueryRow("SELECT count(*) FROM notices"+cond, args...).Scan(&total); err != nil {
		return []model.Notice{}, 0, counts
	}

	sqlText := `SELECT id, coalesce(path,''), coalesce(url,''), coalesce(title,''), coalesce(date,''),
			coalesce(column_name,''), coalesce(category,''), coalesce(status,''), coalesce(term,''),
			coalesce(is_exam,0), coalesce(course,''), coalesce(exam_date,''), coalesce(exam_start,''),
			coalesce(exam_end,''), coalesce(location,''), coalesce(roster_seats,0)
		FROM notices` + cond + ` ORDER BY ord`
	listArgs := append([]any{}, args...)
	if q.Limit > 0 {
		sqlText += " LIMIT ?"
		listArgs = append(listArgs, q.Limit)
	} else if q.Offset > 0 {
		// 内存后端不设 Limit 也支持从偏移处取，SQLite 要先关掉默认上限。
		sqlText += " LIMIT -1"
	}
	if q.Offset > 0 {
		sqlText += " OFFSET ?"
		listArgs = append(listArgs, q.Offset)
	}

	rows, err := s.db.Query(sqlText, listArgs...)
	if err != nil {
		return []model.Notice{}, total, counts
	}
	defer rows.Close()
	out := []model.Notice{}
	for rows.Next() {
		var n model.Notice
		var isExam int
		var seatCount int
		if err := rows.Scan(&n.ID, &n.Path, &n.URL, &n.Title, &n.Date, &n.Column, &n.Category,
			&n.Status, &n.Term, &isExam, &n.Course, &n.ExamDate, &n.ExamStart, &n.ExamEnd,
			&n.Location, &seatCount); err != nil {
			return []model.Notice{}, total, counts
		}
		n.IsExam = isExam == 1
		n.SeatCount = seatCount
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return []model.Notice{}, total, counts
	}

	// 列表同样带附件与考场范围。用一次 IN 查询批量取回再按通知分组，
	// 避免每行再查一次造成 N+1。
	if len(out) > 0 {
		ids := make([]string, len(out))
		for i := range out {
			ids[i] = out[i].ID
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args2 := make([]any, len(ids))
		for i, id := range ids {
			args2[i] = id
		}

		att := map[string][]model.Attachment{}
		if arows, err := s.db.Query(`SELECT notice_id, coalesce(name,''), coalesce(url,''),
				coalesce(ext,'') FROM attachments WHERE notice_id IN (`+marks+`) ORDER BY ord`, args2...); err == nil {
			for arows.Next() {
				var id string
				var a model.Attachment
				if arows.Scan(&id, &a.Name, &a.URL, &a.Ext) == nil {
					att[id] = append(att[id], a)
				}
			}
			arows.Close()
		}

		rooms := map[string][]model.RoomRange{}
		if rrows, err := s.db.Query(`SELECT notice_id, coalesce(room_no,''), coalesce(room,''),
				coalesce(sid_start,''), coalesce(sid_end,''), coalesce(klass,''), coalesce(cnt,''),
				coalesce(teacher,'') FROM rooms WHERE notice_id IN (`+marks+`) ORDER BY ord`, args2...); err == nil {
			for rrows.Next() {
				var id string
				var r model.RoomRange
				if rrows.Scan(&id, &r.RoomNo, &r.Room, &r.SIDStart, &r.SIDEnd, &r.Klass,
					&r.Count, &r.Teacher) == nil {
					rooms[id] = append(rooms[id], r)
				}
			}
			rrows.Close()
		}

		for i := range out {
			out[i].Attachments = att[out[i].ID]
			out[i].Rooms = rooms[out[i].ID]
		}
	}
	return out, total, counts
}

// Lookup 按学号或姓名查座位，学号优先。
func (s *SQLite) Lookup(sid string) LookupResult {
	sid = strings.TrimSpace(sid)
	res := LookupResult{Query: sid, Hits: []model.SeatHit{}}
	if sid == "" {
		return res
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`SELECT coalesce(n.course,''), coalesce(n.exam_date,''),
			coalesce(n.exam_start,''), coalesce(n.exam_end,''), coalesce(n.location,''),
			coalesce(s.room_no,''), coalesce(s.room,''), coalesce(s.seat,''), coalesce(s.sid,''),
			coalesce(s.name,''), coalesce(s.klass,''), coalesce(s.teacher,''),
			n.id, coalesce(n.url,''), coalesce(n.roster_file_key,''),
			coalesce(n.roster_source_url,'')
		FROM seats s JOIN notices n ON n.id = s.notice_id
		WHERE s.sid_key = ?`, strings.ToUpper(sid))
	if err != nil {
		return res
	}
	defer rows.Close()
	today := time.Now().Format("2006-01-02")
	for rows.Next() {
		var h model.SeatHit
		if err := rows.Scan(&h.Course, &h.ExamDate, &h.ExamStart, &h.ExamEnd, &h.Location,
			&h.RoomNo, &h.Room, &h.Seat, &h.SID, &h.Name, &h.Klass, &h.Teacher,
			&h.NoticeID, &h.NoticeURL, &h.SourceFile, &h.SourceURL); err != nil {
			return res
		}
		h.Past = h.ExamDate < today
		res.Hits = append(res.Hits, h)
	}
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

// All 返回全部完整通知，管理后台统计用。
func (s *SQLite) All() []model.Notice {
	s.mu.RLock()
	ids := []string{}
	if rows, err := s.db.Query("SELECT id FROM notices ORDER BY ord"); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	s.mu.RUnlock()

	out := make([]model.Notice, 0, len(ids))
	for _, id := range ids {
		if n, ok := s.Notice(id); ok {
			out = append(out, *n)
		}
	}
	return out
}

// FilePath 返回源文件的本地绝对路径。附件目录与存储后端无关。
func (s *SQLite) FilePath(key string) (string, bool) {
	if key == "" || strings.ContainsAny(key, `/\`) {
		return "", false
	}
	p := filepath.Join(s.dataDir, "files", key+".xlsx")
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}
