package crawl

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"exam-notice/internal/model"
)

// ListItem 是列表页上的一条记录。
type ListItem struct {
	Path   string
	URL    string
	Title  string
	Date   string
	Column string
}

var (
	reAllCount = regexp.MustCompile(`all_count"[^>]*>\s*(\d+)`)
	reAllPages = regexp.MustCompile(`all_pages"[^>]*>\s*(\d+)`)

	reExamTime = regexp.MustCompile(`考试时间[:：]?\s*(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日` +
		`[^\d\n]{0,20}?(\d{1,2}[:：]\d{2})\s*(?:--|—|－|~|至|到|-{1,2})\s*(\d{1,2}[:：]\d{2})`)
	reExamLoc = regexp.MustCompile(`考试地点[:：]?\s*([^\n\t]{2,100})`)
	reTerm    = regexp.MustCompile(`(\d{4}\s*-\s*\d{4}\s*学年\s*[春秋]\s*学期|20\d{2}\s*年?\s*[春秋]季?学期)`)

	reRoom    = regexp.MustCompile(`^(?:[IVXⅠⅡⅢⅣ]{1,4}\s*-\s*[A-Z]?\d{1,4}|格物\s*[A-Z]?\d{1,4})$`)
	reRoomNo  = regexp.MustCompile(`^(?:江阴)?第\s*[\d一二三四五六七八九十]+\s*考场$`)
	reCount   = regexp.MustCompile(`^\d{1,3}$`)
	reKlass   = regexp.MustCompile(`^\d+\s*班$|\d+班`)
	reSIDTok  = regexp.MustCompile(`[0-9A-Za-z]{6,}`)
	reSIDOnly = regexp.MustCompile(`^[0-9A-Za-z]{6,}$`)
	reHasHan  = regexp.MustCompile(`\p{Han}`)
	reRange   = regexp.MustCompile(`[-—~－至]`)
	reSpaces  = regexp.MustCompile(`\s+`)

	reHSpace    = regexp.MustCompile(`[ \t]{2,}`)
	reTabEdge   = regexp.MustCompile(`[ \t]*\t[ \t]*`)
	reLineEdge  = regexp.MustCompile(`[ \t]*\n[ \t]*`)
	reBlankLine = regexp.MustCompile(`\n{2,}`)
)

// Counts 返回列表页上标注的总条数与总页数。
func Counts(page string) (total, pages int) {
	if m := reAllCount.FindStringSubmatch(page); m != nil {
		fmt.Sscanf(m[1], "%d", &total)
	}
	if m := reAllPages.FindStringSubmatch(page); m != nil {
		fmt.Sscanf(m[1], "%d", &pages)
	}
	if pages < 1 {
		pages = 1
	}
	return
}

// ParseList 从列表页 HTML 中提取条目。优先 ul.news_ul，找不到时退回全页扫描。
func ParseList(page string) []ListItem {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return nil
	}
	var ul *html.Node
	var findUl func(*html.Node)
	findUl = func(n *html.Node) {
		if ul != nil {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Ul && hasClass(n, "news_ul") {
			ul = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			findUl(c)
		}
	}
	findUl(doc)
	scope := ul
	if scope == nil {
		scope = doc
	}

	var out []ListItem
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Li {
			if it, ok := itemFromLi(n); ok {
				out = append(out, it)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(scope)
	return out
}

func itemFromLi(li *html.Node) (ListItem, bool) {
	var a *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if a != nil {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.A {
			if href := attr(n, "href"); href != "" {
				a = n
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(li)
	if a == nil {
		return ListItem{}, false
	}
	href := attr(a, "href")
	if strings.HasPrefix(href, "javascript:") || strings.HasPrefix(href, "#") {
		return ListItem{}, false
	}
	if !isArticlePath(href) {
		return ListItem{}, false
	}
	title := strings.TrimSpace(attr(a, "title"))
	if title == "" {
		title = strings.TrimSpace(nodeText(a))
	}
	title = reSpaces.ReplaceAllString(title, " ")
	date := ""
	var findSpan func(*html.Node)
	findSpan = func(n *html.Node) {
		if date != "" {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Span {
			if t := strings.TrimSpace(nodeText(n)); t != "" {
				date = t
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			findSpan(c)
		}
	}
	findSpan(li)
	return ListItem{Path: href, URL: href, Title: title, Date: date}, true
}

// isArticlePath 判断链接是否指向文章正文页。
// 列表里偶尔混入附件直链（/_upload/...rar 等），这类链接抓回来是二进制，必须排除。
func isArticlePath(href string) bool {
	h := strings.ToLower(href)
	if strings.HasPrefix(h, "/_upload/") || strings.HasPrefix(h, "http") {
		return false
	}
	if i := strings.IndexAny(h, "?#"); i >= 0 {
		h = h[:i]
	}
	switch path.Ext(h) {
	case ".htm", ".html", ".shtml":
		return !strings.HasSuffix(h, "/list.htm") && !strings.HasSuffix(h, "/list.html")
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, cls string) bool {
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == cls {
			return true
		}
	}
	return false
}

// nodeText 取节点内纯文本。
func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
		}
		if x.Type == html.ElementNode && (x.DataAtom == atom.Br || x.DataAtom == atom.P) {
			b.WriteString(" ")
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// Table 是页面上的一张表，行为单元格文本切片。
type Table [][]string

// ExtractTables 把页面里的所有表格抽成结构化数据。
// 只取最外层 table，嵌套表格计入外层单元格文本，与浏览器渲染结果一致。
func ExtractTables(root *html.Node) []Table {
	var tables []Table
	var walk func(*html.Node, int)
	walk = func(n *html.Node, depth int) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Table {
			depth++
			if depth == 1 {
				if t, ok := buildTable(n); ok {
					tables = append(tables, t)
				}
				// 外层表已整体读取，不再向内递归
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, depth)
		}
	}
	walk(root, 0)
	return tables
}

func buildTable(tbl *html.Node) (Table, bool) {
	rows := Table{}
	var eachRow func(*html.Node)
	eachRow = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Tr {
			rows = append(rows, collectRow(n))
			return // 不进入 tr 内部，避免嵌套表的行混进来
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			eachRow(c)
		}
	}
	eachRow(tbl)
	if len(rows) < 2 {
		return nil, false
	}
	return rows, true
}

func collectRow(tr *html.Node) []string {
	var cells []string
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if c.DataAtom != atom.Td && c.DataAtom != atom.Th {
			continue
		}
		cells = append(cells, cellText(c))
	}
	return cells
}

func cellText(td *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			return
		}
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Br, atom.P, atom.Div, atom.Table, atom.Tr:
				b.WriteString(" ")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(td)
	return strings.TrimSpace(reSpaces.ReplaceAllString(b.String(), " "))
}

// classifyCell 按单元格内容判断它属于哪一列，绕开表头错位问题。
func classifyCell(text string) string {
	if text == "" {
		return ""
	}
	t := strings.ReplaceAll(text, " ", "")
	switch {
	case reRoomNo.MatchString(t):
		return "room_no"
	case reRoom.MatchString(t):
		return "room"
	}
	toks := reSIDTok.FindAllString(t, -1)
	if len(toks) >= 2 && reRange.MatchString(t) {
		return "sid_range"
	}
	if len(toks) == 1 && reSIDOnly.MatchString(t) {
		return "sid_range"
	}
	if reCount.MatchString(t) {
		return "count"
	}
	// 合并列“班级/教师”写成 2班/王恺鹏，按斜杠拆成两段。
	if strings.Contains(t, "/") && strings.Contains(t, "班") {
		return "klass"
	}
	if reKlass.MatchString(t) {
		return "klass"
	}
	if reHasHan.MatchString(t) {
		return "teacher"
	}
	return ""
}

var roomColumns = map[string]string{
	"考场": "room_no", "学号范围": "sid_range", "学号": "sid_range",
	"教室": "room", "考试地点": "room", "班级": "klass",
	"班级/教师": "klass", "班级/任课教师": "klass",
	"人数": "count", "教师": "teacher", "任课教师": "teacher",
}

// ExtractRooms 合并页面内所有考场表，按内容特征识别列，并处理跨行合并单元格。
func ExtractRooms(tables []Table) []model.RoomRange {
	var collected []model.RoomRange
	for _, tb := range tables {
		if len(tb) < 2 {
			continue
		}
		header := make([]string, len(tb[0]))
		hasRoom := false
		for i, h := range tb[0] {
			header[i] = strings.ReplaceAll(reSpaces.ReplaceAllString(h, ""), "\u00a0", "")
			if strings.Contains(header[i], "考场") {
				hasRoom = true
			}
		}
		if !hasRoom {
			continue
		}
		headerMap := map[string]int{}
		for pos, name := range header {
			if field, ok := roomColumns[name]; ok {
				if _, exists := headerMap[field]; !exists {
					headerMap[field] = pos
				}
			}
		}

		lastNo, lastRoom := "", ""
		for _, raw := range tb[1:] {
			if len(raw) == 0 {
				continue
			}
			rec := model.RoomRange{}
			for pos, cell := range raw {
				field := classifyCell(cell)
				if field == "" {
					for f, p := range headerMap {
						if p == pos {
							field = f
							break
						}
					}
				}
				switch field {
				case "":
					continue
				case "sid_range":
					toks := reSIDTok.FindAllString(cell, -1)
					if len(toks) == 0 {
						continue
					}
					a := toks[0]
					bb := a
					if len(toks) > 1 {
						bb = toks[1]
					}
					if bb < a {
						a, bb = bb, a
					}
					rec.SIDStart, rec.SIDEnd = a, bb
				case "klass":
					if strings.Contains(cell, "/") {
						parts := strings.SplitN(cell, "/", 2)
						if rec.Klass == "" {
							rec.Klass = strings.TrimSpace(parts[0])
						}
						if rec.Teacher == "" {
							rec.Teacher = strings.TrimSpace(parts[1])
						}
					} else if rec.Klass == "" {
						rec.Klass = strings.TrimSpace(cell)
					}
				case "teacher":
					if rec.Teacher != "" && !strings.Contains(rec.Teacher, cell) {
						rec.Teacher = strings.TrimSpace(rec.Teacher + " " + cell)
					} else if rec.Teacher == "" {
						rec.Teacher = strings.TrimSpace(cell)
					}
				case "room_no":
					if rec.RoomNo == "" {
						rec.RoomNo = strings.TrimSpace(cell)
					}
				case "room":
					if rec.Room == "" {
						rec.Room = strings.TrimSpace(cell)
					}
				case "count":
					if rec.Count == "" {
						rec.Count = strings.TrimSpace(cell)
					}
				}
			}
			// 跨行合并：考场号与教室沿用上一行
			if rec.RoomNo == "" {
				rec.RoomNo = lastNo
			}
			if rec.Room == "" {
				rec.Room = lastRoom
			}
			if rec.RoomNo != "" {
				lastNo, lastRoom = rec.RoomNo, rec.Room
			}
			if rec.SIDStart == "" && rec.Room == "" {
				continue
			}
			collected = append(collected, rec)
		}
	}

	seen := map[string]int{}
	var out []model.RoomRange
	for _, r := range collected {
		// 同一考场在页面上可能被拆成两行（学号区间不同），合并人数并保留最大区间端点。
		sig := r.RoomNo + "|" + r.Room
		if i, ok := seen[sig]; ok {
			out[i].Count = addCount(out[i].Count, r.Count)
			if r.SIDEnd > out[i].SIDEnd {
				out[i].SIDEnd = r.SIDEnd
			}
			continue
		}
		seen[sig] = len(out)
		out = append(out, r)
	}
	return out
}

// addCount 把两个人数相加，任一侧不是纯数字时保留原值。
func addCount(a, b string) string {
	x, err1 := strconv.Atoi(a)
	y, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil {
		return a
	}
	return strconv.Itoa(x + y)
}

// htmlToText 把正文 HTML 转成纯文本，块级元素换行，单元格用制表符分隔。
func htmlToText(root *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			return
		}
		if n.Type != html.ElementNode {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			return
		}
		switch n.DataAtom {
		case atom.Script, atom.Style:
			return
		case atom.Br, atom.P, atom.Div, atom.Tr, atom.H1, atom.H2, atom.H3, atom.H4:
			b.WriteString("\n")
		case atom.Td, atom.Th:
			b.WriteString("\t")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	txt := strings.ReplaceAll(b.String(), "\u00a0", " ")
	txt = strings.ReplaceAll(txt, "\u3000", " ")
	// 只压缩行内空白，保留换行与制表符，否则正文会变成一整行，
	// 按行定位的字段（考试地点等）会连表格内容一起吞下去。
	txt = reHSpace.ReplaceAllString(txt, " ")
	txt = reTabEdge.ReplaceAllString(txt, "\t")
	txt = reLineEdge.ReplaceAllString(txt, "\n")
	txt = reBlankLine.ReplaceAllString(txt, "\n")
	return strings.TrimSpace(txt)
}

// plainText 把正文文本压成适合展示的单行，去掉制表符与空行。
func plainText(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = reHSpace.ReplaceAllString(s, " ")
	s = reLineEdge.ReplaceAllString(s, "\n")
	s = reBlankLine.ReplaceAllString(s, "\n")
	return strings.TrimSpace(s)
}

// cutLocation 截掉地点后面紧跟的表格表头与后续句子。
func cutLocation(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "。；;"); i >= 0 {
		s = s[:i]
	}
	for _, stop := range []string{"考 场", "考场", "学号", "人数", "任课教师", "教师", "班级"} {
		if i := strings.Index(s, stop); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimRight(strings.TrimSpace(s), "，,。.、；;:： ")
}

// findContent 找正文容器。webplus 把正文写成 class="wp_articlecontent"，
// 部分模板用 id 或 vsb_content 标记，都找不到时退回整篇文档。
func findContent(root *html.Node) *html.Node {
	var found *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode {
			id := attr(n, "id")
			if id == "wp_articlecontent" || id == "vsb_content" ||
				hasClass(n, "wp_articlecontent") || hasClass(n, "v_news_content") {
				found = n
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

// findByID 按 id 查找节点。
func findByID(root *html.Node, id string) *html.Node {
	var found *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode && attr(n, "id") == id {
			found = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

// CategoryRule 是分类规则。
type CategoryRule struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
}

// CategorySet 是生效的分类规则集合。
type CategorySet struct {
	Rules    []CategoryRule
	Fallback string
	Source   string
}

var builtinCategories = []CategoryRule{
	{Name: "考试安排", Pattern: `考试安排|考场安排|考试时间安排`},
	{Name: "考试报名", Pattern: `考试报名|四六级|普通话`},
	{Name: "国际交流", Pattern: `国际|出国|公派|俄乌白|访学|留学|海外`},
	{Name: "选课与课程", Pattern: `选课|课程|在线学习|自主学习|英语分级|英语水平|实验安排|学习指南|教材|培养计划`},
	{Name: "项目与课题", Pattern: `申报|课题|立项|结题|创新计划|工作站|教改|专业实践`},
	{Name: "学位与论文", Pattern: `学位|论文|开题|答辩|盲审|评定委员会|导师`},
	{Name: "学术活动", Pattern: `论坛|征文|暑期学校|交流会|宣讲会|学术会议`},
	{Name: "公示公告", Pattern: `公示|名单|评选|推荐`},
}

// LoadCategories 优先读取 rules.json，缺失时使用内置规则。
func LoadCategories(path string) CategorySet {
	type file struct {
		Categories []CategoryRule `json:"categories"`
		Fallback   string         `json:"fallback"`
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		var f file
		if err := json.Unmarshal(raw, &f); err == nil && len(f.Categories) > 0 {
			fb := f.Fallback
			if fb == "" {
				fb = "其他通知"
			}
			return CategorySet{Rules: f.Categories, Fallback: fb, Source: path}
		}
	}
	return CategorySet{Rules: builtinCategories, Fallback: "其他通知", Source: "内置规则"}
}

// Classify 按标题分类。
func (c CategorySet) Classify(title string) string {
	for _, r := range c.Rules {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			continue
		}
		if re.MatchString(title) {
			return r.Name
		}
	}
	return c.Fallback
}

// ExtractCourse 从标题里取出课程名。
func ExtractCourse(title string) string {
	t := title
	for _, p := range []string{
		`^\d{4}\s*-\s*\d{4}\s*学年`,
		`^.*?[春秋]\s*学期`,
		`^\d{4}\s*年`,
	} {
		if re, err := regexp.Compile(p); err == nil {
			t = re.ReplaceAllString(t, "")
		}
	}
	if re, err := regexp.Compile(`研究生|硕士|博士`); err == nil {
		t = re.ReplaceAllStringFunc(t, func(s string) string {
			return ""
		})
	}
	for _, p := range []string{
		`(课程)?考试(时间)?安排.*$`,
		`[（(][^）)]*[）)]$`,
	} {
		if re, err := regexp.Compile(p); err == nil {
			t = re.ReplaceAllString(t, "")
		}
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return title
	}
	return t
}
