package reviewclient

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	wire "code-review-agent/internal/reviewwire"
)

type lineRange struct{ start, end int }
type selection struct {
	path   string
	raw    bool
	ranges []lineRange
	tail   int
}

func parseSelection(p string) (selection, error) {
	s := selection{path: p}
	parts := strings.Split(p, ":")
	if len(parts) > 1 && len(parts[0]) == 1 && len(parts[1]) > 0 && (parts[1][0] == '\\' || parts[1][0] == '/') {
		parts = append([]string{parts[0] + ":" + parts[1]}, parts[2:]...)
	}
	s.path = parts[0]
	for _, part := range parts[1:] {
		if part == "raw" {
			s.raw = true
			continue
		}
		if s.tail != 0 || len(s.ranges) > 0 {
			return s, errors.New("重复的行选择器")
		}
		for _, v := range strings.Split(part, ",") {
			var r lineRange
			if strings.HasPrefix(v, "-") {
				n, err := strconv.Atoi(v[1:])
				if err != nil || n < 1 || n > 20000 {
					return s, errors.New("尾部行数无效")
				}
				s.tail = n
				continue
			}
			n, rest, has := strings.Cut(v, "+")
			if has {
				start, e := strconv.Atoi(n)
				count, e2 := strconv.Atoi(rest)
				if e != nil || e2 != nil || start < 1 || count < 1 || start > 10000000 || count > 10000000 {
					return s, errors.New("行选择器无效")
				}
				r = lineRange{start, start + count - 1}
			} else {
				n, rest, has = strings.Cut(v, "-")
				start, e := strconv.Atoi(n)
				if e != nil || start < 1 || start > 10000000 {
					return s, errors.New("起始行无效")
				}
				end := start
				if has {
					end = 10000000
					if rest != "" {
						var e error
						end, e = strconv.Atoi(rest)
						if e != nil || end < start || end > 10000000 {
							return s, errors.New("结束行无效")
						}
					}
				}
				r = lineRange{start, end}
			}
			s.ranges = append(s.ranges, r)
		}
	}
	if s.path == "" || len(s.ranges) > 20 || s.tail > 0 && len(s.ranges) > 0 {
		return s, errors.New("路径或行选择器无效")
	}
	return s, nil
}
func (s selection) wanted(n int) bool {
	for _, r := range s.ranges {
		a, b := r.start, r.end
		if !s.raw {
			a = max(1, a-1)
			b += 3
		}
		if n >= a && n <= b {
			return true
		}
	}
	return len(s.ranges) == 0
}
func readPaths(ctx context.Context, dir string, v wire.ReadArgs) any {
	result := make([]map[string]any, len(v.Paths))
	var wg sync.WaitGroup
	for i, p := range v.Paths {
		wg.Add(1)
		go func() { defer wg.Done(); result[i] = readPath(ctx, dir, p) }()
	}
	wg.Wait()
	return map[string]any{"files": result}
}
func readPath(ctx context.Context, dir, input string) map[string]any {
	out := map[string]any{"path": input}
	s, err := parseSelection(input)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	p := s.path
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	st, err := os.Stat(p)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		out["error"] = "不是普通文件或目录"
		return out
	}
	// Each parallel item has a bounded page; more can be requested by selector.
	const pageLimit = wire.MaxToolOutput
	var b strings.Builder
	next := 0
	appendLine := func(n int, text string) bool {
		row := text + "\n"
		if !s.raw {
			row = fmt.Sprintf("%d: %s\n", n, text)
		}
		if b.Len()+len(row) > pageLimit {
			next = n
			return false
		}
		b.WriteString(row)
		return true
	}
	if st.IsDir() {
		d, err := os.Open(p)
		if err != nil {
			out["error"] = err.Error()
			return out
		}
		defer d.Close()
		entries, err := d.ReadDir(50001)
		if err != nil && err != io.EOF {
			out["error"] = err.Error()
			return out
		}
		if len(entries) > 50000 {
			out["error"] = "目录条目超过 50000，请选择子目录"
			return out
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		if len(s.ranges) == 0 && s.tail == 0 {
			s.ranges = []lineRange{{1, 12}}
			s.raw = true
		}
		for i, e := range entries {
			if ctx.Err() != nil {
				out["error"] = "读取已取消"
				return out
			}
			if s.tail > 0 && i < len(entries)-s.tail {
				continue
			}
			if !s.wanted(i + 1) {
				continue
			}
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			if !appendLine(i+1, name) {
				break
			}
		}
		if next == 0 && len(s.ranges) > 0 {
			last := s.ranges[len(s.ranges)-1].end
			if !s.raw {
				last += 3
			}
			if last < len(entries) {
				next = last + 1
			}
		}
		out["entries"] = len(entries)
	} else {
		if st.Size() > 64<<20 {
			out["error"] = "文件超过 64 MiB，请用 Python 按需处理"
			return out
		}
		f, e := os.Open(p)
		if e != nil {
			out["error"] = e.Error()
			return out
		}
		defer f.Close()
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 4096), 2<<20)
		var tail []string
		total := 0
		if s.tail > 0 {
			tail = make([]string, s.tail)
		}
		for scan.Scan() {
			if ctx.Err() != nil {
				out["error"] = "读取已取消"
				return out
			}
			text := scan.Text()
			total++
			if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
				out["error"] = "不是 UTF-8 文本，请使用 Python 处理二进制"
				return out
			}
			if s.tail > 0 {
				tail[(total-1)%s.tail] = text
				continue
			}
			if s.wanted(total) && !appendLine(total, text) {
				break
			}
		}
		if e := scan.Err(); e != nil {
			out["error"] = e.Error()
			return out
		}
		if s.tail > 0 {
			for n := max(1, total-s.tail+1); n <= total; n++ {
				if !appendLine(n, tail[(n-1)%s.tail]) {
					break
				}
			}
		}
		out["bytes"] = st.Size()
	}
	out["content"] = b.String()
	out["truncated"] = next > 0
	if next > 0 {
		out["next_path"] = fmt.Sprintf("%s:%d-:raw", s.path, next)
		if b.Len() == 0 {
			out["warning"] = "单行超过输出页上限，请用 Python 分段读取"
		}
	}
	return out
}
