// Package logx 提供控制台输出。所有运维信息只走标准输出与标准错误，
// 不写日志文件，方便在容器里用 docker logs 或 systemd journal 直接看。
package logx

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

var mu sync.Mutex

// stamp 带日期，因为日志会被 logrotate 切成历史文件，
// 只有时分秒的话跨天之后分不清一条记录属于哪一天。
func stamp() string { return time.Now().Format("2006-01-02 15:04:05") }

func emit(w *os.File, tag, format string, args ...any) {
	mu.Lock()
	defer mu.Unlock()
	fmt.Fprintf(w, "%s %s %s\n", stamp(), tag, fmt.Sprintf(format, args...))
}

// Info 输出普通信息。
func Info(format string, args ...any) { emit(os.Stdout, "[信息]", format, args...) }

// Step 输出流程步骤，用箭头前缀方便扫读。
func Step(format string, args ...any) { emit(os.Stdout, "[步骤]", format, args...) }

// Data 输出抓取到的数据条目。
func Data(format string, args ...any) { emit(os.Stdout, "[数据]", format, args...) }

// Warn 输出警告，走标准错误。
func Warn(format string, args ...any) { emit(os.Stderr, "[警告]", format, args...) }

// Error 输出错误，走标准错误。
func Error(format string, args ...any) { emit(os.Stderr, "[错误]", format, args...) }

// Banner 打印一个带上下边框的标题块，用于启动信息。
func Banner(title string, lines []string) {
	width := len([]rune(title)) + 4
	for _, l := range lines {
		if n := len([]rune(l)) + 2; n > width {
			width = n
		}
	}
	bar := strings.Repeat("=", width)
	mu.Lock()
	defer mu.Unlock()
	fmt.Fprintln(os.Stdout, bar)
	fmt.Fprintf(os.Stdout, "  %s\n", title)
	fmt.Fprintln(os.Stdout, strings.Repeat("-", width))
	for _, l := range lines {
		fmt.Fprintf(os.Stdout, "  %s\n", l)
	}
	fmt.Fprintln(os.Stdout, bar)
}

// Table 以等宽列打印多行数据，用于键列表与数据摘要。
func Table(headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = runeLen(h)
	}
	for _, r := range rows {
		for i, c := range r {
			if i < len(widths) && runeLen(c) > widths[i] {
				widths[i] = runeLen(c)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	var head []string
	for i, h := range headers {
		head = append(head, pad(h, widths[i]))
	}
	fmt.Fprintln(os.Stdout, strings.Join(head, "  "))
	var sep []string
	for _, w := range widths {
		sep = append(sep, strings.Repeat("-", w))
	}
	fmt.Fprintln(os.Stdout, strings.Join(sep, "  "))
	for _, r := range rows {
		var cells []string
		for i := range headers {
			v := ""
			if i < len(r) {
				v = r[i]
			}
			cells = append(cells, pad(v, widths[i]))
		}
		fmt.Fprintln(os.Stdout, strings.Join(cells, "  "))
	}
}

// runeLen 返回终端显示宽度。中日韩字符与全角符号按两个字符宽计算，
// 否则中文列会错位。
func runeLen(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case r >= 0x1100 && r <= 0x115F, // 朝鲜文字母
			r >= 0x2E80 && r <= 0xA4CF, // 部首、假名、汉字
			r >= 0xAC00 && r <= 0xD7A3, // 谚文音节
			r >= 0xF900 && r <= 0xFAFF, // 兼容汉字
			r >= 0xFE30 && r <= 0xFE6F, // 兼容形式
			r >= 0xFF00 && r <= 0xFF60, // 全角
			r >= 0xFFE0 && r <= 0xFFE6:
			w += 2
		default:
			w++
		}
	}
	return w
}

func pad(s string, w int) string {
	n := runeLen(s)
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}
