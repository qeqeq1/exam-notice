// Package roster 解析考试签到单 xlsx，抽取逐人座位信息。
package roster

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/xuri/excelize/v2"

	"exam-notice/internal/model"
)

// headerKeys 是签到单可能出现的列名，用来定位表头行。
var headerKeys = map[string]bool{
	"座位号": true, "学号": true, "姓名": true, "班级": true,
	"考场": true, "任课教师": true, "教室": true,
}

var reIntegralFloat = regexp.MustCompile(`^\d+\.0+$`)

// reSheetClock 匹配签到单抬头里的考试时段，例如 “第1考场　2026年12月13日 8:20—10:20　I-201”。
var reSheetClock = regexp.MustCompile(`(\d{1,2}[:：]\d{2})\s*[—–\-~至]+\s*(\d{1,2}[:：]\d{2})`)

// Meta 是签到单抬头里读到的附加信息。
type Meta struct {
	SheetStart string
	SheetEnd   string
}

// Person 是签到单里的一行，比 Seat 多出分组所需的字段。
type Person struct {
	Seat    string
	SID     string
	Name    string
	Klass   string
	RoomNo  string
	Room    string
	Teacher string
}

// Parse 读取整个工作簿，遍历所有工作表，返回去重后的人员列表。
// 表头行不按固定行号取，而是找同时含“学号”且至少命中 4 个已知列名的那一行，
// 因此标题占一行、标题加副标题占两行的附件都能正确处理。
func Parse(path string) ([]Person, Meta, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, Meta{}, err
	}
	defer f.Close()

	var people []Person
	var meta Meta
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			continue
		}
		hi := -1
		var header []string
		for i := 0; i < len(rows) && i < 12; i++ {
			cells := normalizeRow(rows[i])
			if meta.SheetStart == "" {
				if m := reSheetClock.FindStringSubmatch(strings.Join(cells, " ")); m != nil {
					meta.SheetStart = normClock(m[1])
					meta.SheetEnd = normClock(m[2])
				}
			}
			if containsCell(cells, "学号") && countKnown(cells) >= 4 {
				hi, header = i, cells
				break
			}
		}
		if hi < 0 {
			continue
		}
		col := map[string]int{}
		for i, name := range header {
			if headerKeys[name] {
				if _, ok := col[name]; !ok {
					col[name] = i
				}
			}
		}

		for _, r := range rows[hi+1:] {
			sid := pick(r, col, "学号")
			if !validSID(sid) {
				continue
			}
			roomNo := pick(r, col, "考场")
			if roomNo == "" {
				roomNo = sheet
			}
			people = append(people, Person{
				Seat:    pick(r, col, "座位号"),
				SID:     sid,
				Name:    pick(r, col, "姓名"),
				Klass:   pick(r, col, "班级"),
				RoomNo:  roomNo,
				Room:    pick(r, col, "教室"),
				Teacher: pick(r, col, "任课教师"),
			})
		}
	}

	seen := map[string]bool{}
	out := people[:0]
	for _, p := range people {
		key := p.SID + "|" + p.RoomNo
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out, meta, nil
}

// normClock 把 8:5 补成 08:05，全角冒号统一成半角。
func normClock(s string) string {
	s = strings.ReplaceAll(s, "：", ":")
	parts := strings.SplitN(s, ":", 2)
	if len(parts) != 2 {
		return s
	}
	var h, m int
	for _, r := range parts[0] {
		if r >= '0' && r <= '9' {
			h = h*10 + int(r-'0')
		}
	}
	for _, r := range parts[1] {
		if r >= '0' && r <= '9' {
			m = m*10 + int(r-'0')
		}
	}
	return fmt.Sprintf("%02d:%02d", h, m)
}

// Group 按考场分组，保持签到单中的出现顺序。
// 同一考场内可能出现多名任课教师（高等工程数学Ⅰ有 2 个考场属于这种情况），
// 组上的 teacher 按出现顺序用斜杠连接，不取第一行了事。
func Group(people []Person) []model.SeatGroup {
	idx := map[string]int{}
	var groups []model.SeatGroup
	teachers := [][]string{}
	seen := map[string]bool{}
	for _, p := range people {
		key := p.RoomNo + "|" + p.Room
		i, ok := idx[key]
		if !ok {
			i = len(groups)
			idx[key] = i
			groups = append(groups, model.SeatGroup{RoomNo: p.RoomNo, Room: p.Room})
			teachers = append(teachers, nil)
		}
		if p.Teacher != "" {
			tk := key + "|" + p.Teacher
			if !seen[tk] {
				seen[tk] = true
				teachers[i] = append(teachers[i], p.Teacher)
			}
		}
		groups[i].People = append(groups[i].People, model.Seat{
			Seat:  p.Seat,
			SID:   p.SID,
			Name:  p.Name,
			Klass: p.Klass,
		})
	}
	for i := range groups {
		groups[i].Teacher = strings.Join(teachers[i], "/")
	}
	return groups
}

func normalizeRow(row []string) []string {
	out := make([]string, len(row))
	for i, c := range row {
		out[i] = strings.TrimSpace(c)
	}
	return out
}

func containsCell(cells []string, want string) bool {
	for _, c := range cells {
		if c == want {
			return true
		}
	}
	return false
}

func countKnown(cells []string) int {
	n := 0
	for _, c := range cells {
		if headerKeys[c] {
			n++
		}
	}
	return n
}

func cellAt(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	v := strings.TrimSpace(row[i])
	if reIntegralFloat.MatchString(v) {
		v = strings.SplitN(v, ".", 2)[0]
	}
	return v
}

// pick 按列名取值，表头里没有这一列时返回空串。
// 签到单的列并不统一：六份附件中五份没有班级列，高等工程力学没有任课教师列。
// 直接写 col[name] 会在缺列时得到下标 0，把座位号读成班级或教师。
func pick(row []string, col map[string]int, name string) string {
	i, ok := col[name]
	if !ok {
		return ""
	}
	return cellAt(row, i)
}

// validSID 判断单元格内容是否像一个学号。
// 学号绝大多数是纯数字，但联合培养与第二学士学位会出现 823117A00105 这种带字母的编号，
// 因此允许字母，要求长度 6 到 20 位且其中至少有 6 位数字。
func validSID(s string) bool {
	if len(s) < 6 || len(s) > 20 {
		return false
	}
	digits := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
		default:
			return false
		}
	}
	return digits >= 6
}
