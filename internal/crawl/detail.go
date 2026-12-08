package crawl

import (
	"fmt"
	"path"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"exam-notice/internal/model"
)

// ParseDetail 解析详情页，补全考试时间、地点、附件与考场表。
func ParseDetail(pageHTML, base string, it ListItem, cats CategorySet) model.Notice {
	n := model.Notice{
		ID:       Key(it.Path),
		Path:     it.Path,
		URL:      base + it.Path,
		Title:    it.Title,
		Date:     it.Date,
		Column:   it.Column,
		Status:   "ok",
		Category: cats.Classify(it.Title),
	}
	doc, err := html.Parse(strings.NewReader(pageHTML))
	if err != nil {
		n.Status = "error"
		return n
	}
	body := findContent(doc)
	if body == nil {
		body = doc
	}
	text := htmlToText(body)
	n.Text = truncate(plainText(text), 1000)
	n.Rooms = ExtractRooms(ExtractTables(body))
	n.Attachments = collectAttachments(body, base)

	if m := reExamTime.FindStringSubmatch(text); m != nil {
		var y, mo, d int
		fmt.Sscanf(m[1], "%d", &y)
		fmt.Sscanf(m[2], "%d", &mo)
		fmt.Sscanf(m[3], "%d", &d)
		n.ExamDate = fmt.Sprintf("%04d-%02d-%02d", y, mo, d)
		n.ExamStart = normClock(m[4])
		n.ExamEnd = normClock(m[5])
	}
	if m := reExamLoc.FindStringSubmatch(text); m != nil {
		n.Location = cutLocation(m[1])
	}
	if m := reTerm.FindStringSubmatch(it.Title); m != nil {
		n.Term = reSpaces.ReplaceAllString(m[1], "")
	}

	n.IsExam = n.ExamDate != "" ||
		strings.Contains(it.Title, "考试安排") ||
		strings.Contains(it.Title, "考试时间安排") ||
		len(n.Rooms) > 0
	if n.IsExam {
		n.Course = ExtractCourse(it.Title)
	}
	return n
}

// normClock 把 8:5 补成 08:05，全角冒号统一成半角。
func normClock(s string) string {
	s = strings.ReplaceAll(s, "：", ":")
	parts := strings.SplitN(s, ":", 2)
	if len(parts) != 2 {
		return s
	}
	return fmt.Sprintf("%02d:%02d", atoi(parts[0]), atoi(parts[1]))
}

func atoi(s string) int {
	var n int
	for _, r := range s {
		if r < '0' || r > '9' {
			continue
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// collectAttachments 收集正文里指向 /_upload/ 的附件链接。
func collectAttachments(root *html.Node, base string) []model.Attachment {
	var out []model.Attachment
	seen := map[string]bool{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.A {
			href := attr(n, "href")
			if strings.HasPrefix(href, "/_upload/") && !seen[href] {
				seen[href] = true
				name := strings.TrimSpace(attr(n, "title"))
				if name == "" {
					name = strings.TrimSpace(nodeText(n))
				}
				if name == "" {
					name = path.Base(href)
				}
				out = append(out, model.Attachment{
					Name: name,
					URL:  base + href,
					Ext:  strings.ToLower(path.Ext(href)),
				})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}
