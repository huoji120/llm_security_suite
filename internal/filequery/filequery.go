// Package filequery implements workspace-confined file listing and content search.
package filequery

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type ListArgs struct {
	Root          string `json:"root,omitempty"`
	Pattern       string `json:"pattern,omitempty"`
	MaxDepth      int    `json:"max_depth,omitempty"`
	IncludeHidden bool   `json:"include_hidden,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

type SearchArgs struct {
	Query           string   `json:"query,omitempty"`
	Keyword         string   `json:"keyword,omitempty"`
	Text            string   `json:"text,omitempty"`
	Content         string   `json:"content,omitempty"`
	Needle          string   `json:"needle,omitempty"`
	Term            string   `json:"term,omitempty"`
	Pattern         string   `json:"pattern,omitempty"`
	Mode            string   `json:"mode,omitempty"`
	Root            string   `json:"root,omitempty"`
	Dir             string   `json:"dir,omitempty"`
	Directory       string   `json:"directory,omitempty"`
	Include         string   `json:"include,omitempty"`
	Includes        []string `json:"includes,omitempty"`
	FilePattern     string   `json:"file_pattern,omitempty"`
	FilePatterns    []string `json:"file_patterns,omitempty"`
	Path            string   `json:"path,omitempty"`
	Limit           int      `json:"limit,omitempty"`
	CaseInsensitive *bool    `json:"case_insensitive,omitempty"`
	CaseSensitive   bool     `json:"case_sensitive,omitempty"`
	prepared        bool
}

type Entry struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size,omitempty"`
}

type Hit struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Snippet string `json:"snippet"`
}

func decodeStrict(raw string, dst any) error {
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("多余内容")
	}
	return nil
}

func DecodeList(raw string) (ListArgs, error) {
	var a ListArgs
	if err := decodeStrict(raw, &a); err != nil {
		return a, errors.New("list_files 参数必须是完整 JSON 对象")
	}
	if a.Limit <= 0 {
		a.Limit = 500
	}
	if a.Limit > 5000 {
		a.Limit = 5000
	}
	if a.MaxDepth < 0 {
		return a, errors.New("max_depth 不能为负数")
	}
	if _, err := cleanRel(a.Root); err != nil {
		return a, err
	}
	if strings.ContainsRune(a.Pattern, '\x00') {
		return a, errors.New("pattern 不能包含 NUL")
	}
	return a, nil
}

func DecodeSearch(raw string) (SearchArgs, error) {
	var a SearchArgs
	if err := decodeStrict(raw, &a); err != nil {
		return a, errors.New("search_content 参数必须是完整 JSON 对象")
	}
	if err := a.prepare(); err != nil {
		return a, err
	}
	return a, nil
}

func (a *SearchArgs) prepare() error {
	if a.prepared {
		return nil
	}
	first := func(values ...string) string {
		for _, v := range values {
			if strings.TrimSpace(v) != "" {
				return v
			}
		}
		return ""
	}
	if a.Query == "" {
		a.Query = first(a.Keyword, a.Text, a.Content, a.Needle, a.Term)
	}
	if a.Query == "" && strings.TrimSpace(a.Pattern) != "" {
		if looksLikeIncludePattern(a.Pattern) {
			a.Include = first(a.Include, a.Pattern)
		} else {
			a.Query = strings.TrimSpace(a.Pattern)
			if a.Mode == "" {
				a.Mode = "regex"
			}
		}
	} else if a.Include == "" && a.FilePattern == "" && looksLikeIncludePattern(a.Pattern) {
		a.Include = a.Pattern
	}
	if a.Root == "" {
		a.Root = first(a.Path, a.Dir, a.Directory)
	}
	if a.Include == "" {
		a.Include = a.FilePattern
	}
	if len(a.Includes) == 0 {
		a.Includes = a.FilePatterns
	}
	a.Mode = normalizeMode(a.Mode)
	if a.Query == "" {
		return errors.New("search_content 需要非空 query")
	}
	if a.Limit <= 0 {
		a.Limit = 100
	}
	if a.Limit > 1000 {
		a.Limit = 1000
	}
	if _, err := cleanRel(a.Root); err != nil {
		return err
	}
	if _, err := regexp.Compile(a.regexPattern()); a.Mode == "regex" && err != nil {
		return errors.New("正则表达式无效：" + err.Error())
	}
	a.prepared = true
	return nil
}

func (a SearchArgs) caseInsensitive() bool {
	if a.CaseSensitive {
		return false
	}
	if a.CaseInsensitive == nil {
		return true
	}
	return *a.CaseInsensitive
}

func (a SearchArgs) regexPattern() string {
	p := a.Query
	if a.caseInsensitive() && !strings.HasPrefix(p, "(?i)") {
		p = "(?i)" + p
	}
	return p
}

func (a SearchArgs) includePatterns() []string {
	var out []string
	add := func(values ...string) {
		for _, v := range values {
			parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\t' })
			for _, part := range parts {
				if p := strings.TrimSpace(part); p != "" {
					out = append(out, p)
				}
			}
		}
	}
	add(a.Includes...)
	add(a.Include)
	return out
}

func normalizeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "literal", "text", "contains", "substring", "exact":
		return "literal"
	case "regex", "regexp", "regular_expression", "regular-expression":
		return "regex"
	case "fuzzy", "fuzz", "keyword", "keywords":
		return "fuzzy"
	}
	return "literal"
}

func looksLikeIncludePattern(pattern string) bool {
	pattern = strings.TrimSpace(strings.ReplaceAll(pattern, "\\", "/"))
	if pattern == "" {
		return false
	}
	if strings.Contains(pattern, "/") || strings.ContainsAny(pattern, "*?") {
		return true
	}
	for _, suffix := range []string{".go", ".java", ".xml", ".sql", ".js", ".ts", ".tsx", ".jsx", ".vue", ".py", ".php", ".cs", ".cpp", ".c", ".h", ".yaml", ".yml", ".properties"} {
		if strings.HasSuffix(strings.ToLower(pattern), suffix) {
			return true
		}
	}
	return false
}

func cleanRel(input string) (string, error) {
	if strings.TrimSpace(input) == "" {
		return ".", nil
	}
	if strings.ContainsRune(input, '\x00') {
		return "", errors.New("路径包含 NUL")
	}
	p := strings.ReplaceAll(input, "\\", "/")
	if strings.HasPrefix(p, "/") || len(p) >= 2 && p[1] == ':' || strings.HasPrefix(p, "~") {
		return "", errors.New("路径必须是工作区相对路径")
	}
	clean := pathpkg.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("路径不能越出工作区")
	}
	return clean, nil
}

func workspaceRoot(workspace, rel string) (string, error) {
	ws, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	if rel == "." || rel == "" {
		return ws, nil
	}
	root := filepath.Join(ws, filepath.FromSlash(rel))
	relCheck, err := filepath.Rel(ws, root)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errors.New("路径不能越出工作区")
	}
	return root, nil
}

func within(ws, p string) bool {
	rel, err := filepath.Rel(ws, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func hasHiddenComponent(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(part, ".") && part != "." && part != ".." {
			return true
		}
	}
	return false
}

func List(workspace string, a ListArgs) ([]Entry, bool, error) {
	rel, err := cleanRel(a.Root)
	if err != nil {
		return nil, false, err
	}
	ws, err := filepath.Abs(workspace)
	if err != nil {
		return nil, false, err
	}
	root, err := workspaceRoot(ws, rel)
	if err != nil {
		return nil, false, err
	}
	st, err := os.Lstat(root)
	if err != nil {
		return nil, false, err
	}
	if !st.IsDir() {
		return nil, false, errors.New("root 不是目录")
	}
	if st.Mode()&os.ModeSymlink != 0 || !within(ws, root) {
		return nil, false, errors.New("root 不得是符号链接或越出工作区")
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 500
	}
	baseDepth := strings.Count(filepath.ToSlash(rel), "/")
	if rel == "." {
		baseDepth = 0
	}
	var out []Entry
	truncated := false
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if p != root && strings.HasPrefix(name, ".") && !a.IncludeHidden {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relPath, e := filepath.Rel(ws, p)
		if e != nil || !within(ws, p) {
			return nil
		}
		relPath = filepath.ToSlash(relPath)
		if p != root && a.MaxDepth > 0 {
			depth := strings.Count(relPath, "/") - baseDepth
			if depth > a.MaxDepth {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if a.Pattern != "" {
			matched, e := matchPattern(a.Pattern, name)
			if e != nil || !matched {
				return nil
			}
		}
		var size int64
		if info, e := d.Info(); e == nil {
			size = info.Size()
		}
		out = append(out, Entry{Path: relPath, IsDir: d.IsDir(), Size: size})
		if len(out) >= limit {
			truncated = true
			return io.EOF
		}
		return nil
	})
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, truncated, nil
}

func matchPattern(pattern, value string) (bool, error) {
	pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
	if pattern == "" {
		return true, nil
	}
	ok, err := pathpkg.Match(pattern, value)
	if err != nil || ok {
		return ok, err
	}
	return pathpkg.Match(strings.ToLower(pattern), strings.ToLower(value))
}

func Search(workspace string, a SearchArgs) ([]Hit, bool, error) {
	if err := a.prepare(); err != nil {
		return nil, false, err
	}
	rel, err := cleanRel(a.Root)
	if err != nil {
		return nil, false, err
	}
	ws, err := filepath.Abs(workspace)
	if err != nil {
		return nil, false, err
	}
	root, err := workspaceRoot(ws, rel)
	if err != nil {
		return nil, false, err
	}
	st, err := os.Lstat(root)
	if err != nil {
		return nil, false, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil, false, errors.New("root 不得是符号链接")
	}
	if !st.IsDir() {
		return nil, false, errors.New("root 不是目录")
	}
	var re *regexp.Regexp
	if a.Mode == "regex" {
		re, err = regexp.Compile(a.regexPattern())
		if err != nil {
			return nil, false, err
		}
	}
	includes := a.includePatterns()
	var hits []Hit
	truncated := false
	caseInsensitive := a.caseInsensitive()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		relPath, e := filepath.Rel(ws, p)
		if e != nil || !within(ws, p) {
			return nil
		}
		relPath = filepath.ToSlash(relPath)
		relFromRoot, e := filepath.Rel(root, p)
		if e != nil {
			return nil
		}
		relFromRoot = filepath.ToSlash(relFromRoot)
		if len(includes) > 0 {
			ok, e := matchAnyInclude(includes, relFromRoot)
			if e != nil || !ok {
				return nil
			}
		}
		info, e := d.Info()
		if e != nil || info.Size() > 8<<20 {
			return nil
		}
		_ = relPath
		fileHits, e := searchFile(ws, p, relPath, a.Query, a.Mode, re, a.Limit-len(hits), caseInsensitive)
		if e != nil {
			return nil
		}
		hits = append(hits, fileHits...)
		if len(hits) >= a.Limit {
			truncated = true
			return io.EOF
		}
		return nil
	})
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Path == hits[j].Path {
			return hits[i].Line < hits[j].Line
		}
		return hits[i].Path < hits[j].Path
	})
	return hits, truncated, nil
}

func matchAnyInclude(includes []string, rel string) (bool, error) {
	for _, inc := range includes {
		inc = strings.ReplaceAll(strings.TrimSpace(inc), "\\", "/")
		if inc == "" {
			return true, nil
		}
		ok, err := matchInclude(inc, rel)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func matchInclude(inc, rel string) (bool, error) {
	if ok, err := matchIncludeExact(inc, rel); err != nil || ok {
		return ok, err
	}
	return matchIncludeExact(strings.ToLower(inc), strings.ToLower(rel))
}

func matchIncludeExact(inc, rel string) (bool, error) {
	if strings.Contains(inc, "/") {
		return matchGlob(inc, rel)
	}
	base := pathpkg.Base(rel)
	if ok, err := matchGlob(inc, base); err != nil || ok {
		return ok, err
	}
	return matchGlob(inc, rel)
}

func matchGlob(pattern, value string) (bool, error) {
	pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				if i+2 < len(pattern) && pattern[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(pattern[i])))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false, err
	}
	return re.MatchString(value), nil
}

func searchFile(ws, p, relPath, query, mode string, re *regexp.Regexp, limit int, caseInsensitive bool) ([]Hit, error) {
	if limit <= 0 {
		return nil, nil
	}
	if mode == "regex" {
		content, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		matches := re.FindAllStringIndex(string(content), limit)
		var hits []Hit
		text := string(content)
		for _, m := range matches {
			if m[0] == m[1] {
				continue
			}
			line, col := lineColumnAt(text, m[0])
			hits = append(hits, Hit{Path: relPath, Line: line, Column: col, Snippet: strings.TrimSpace(snippetAt(text, m[0]))})
			if len(hits) >= limit {
				break
			}
		}
		return hits, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	var hits []Hit
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		col := matchColumn(line, query, mode, re, caseInsensitive)
		if col == 0 {
			continue
		}
		hits = append(hits, Hit{Path: relPath, Line: lineNo, Column: col, Snippet: strings.TrimSpace(line)})
		if len(hits) >= limit {
			break
		}
	}
	return hits, sc.Err()
}

func matchColumn(line, query, mode string, re *regexp.Regexp, caseInsensitive bool) int {
	switch mode {
	case "regex":
		loc := re.FindStringIndex(line)
		if loc == nil {
			return 0
		}
		return loc[0] + 1
	case "fuzzy":
		idx := fuzzyIndex(line, query)
		if idx < 0 {
			return 0
		}
		return idx + 1
	default:
		if caseInsensitive {
			idx := strings.Index(strings.ToLower(line), strings.ToLower(query))
			if idx < 0 {
				return 0
			}
			return idx + 1
		}
		idx := strings.Index(line, query)
		if idx < 0 {
			return 0
		}
		return idx + 1
	}
}

func fuzzyIndex(line, query string) int {
	lowerLine, lowerQuery := strings.ToLower(line), strings.ToLower(query)
	tokens := strings.Fields(lowerQuery)
	if len(tokens) > 1 {
		best, matched := -1, 0
		for _, tok := range tokens {
			idx := strings.Index(lowerLine, tok)
			if idx < 0 {
				continue
			}
			matched++
			if best < 0 || idx < best {
				best = idx
			}
		}
		if matched > 0 {
			return best
		}
	}
	j := 0
	start := -1
	for i, r := range lowerLine {
		if j < len(lowerQuery) && byte(r) == lowerQuery[j] {
			if start < 0 {
				start = i
			}
			j++
			if j == len(lowerQuery) {
				return start
			}
		}
	}
	return -1
}

func lineColumnAt(content string, offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(content) {
		offset = len(content)
	}
	line, lineStart := 1, 0
	for i, r := range content[:offset] {
		if r == '\n' {
			line++
			lineStart = i + 1
		}
	}
	return line, offset - lineStart + 1
}

func snippetAt(content string, offset int) string {
	start := strings.LastIndex(content[:offset], "\n") + 1
	end := strings.Index(content[offset:], "\n")
	if end < 0 {
		end = len(content)
	} else {
		end += offset
	}
	if end-start > 2000 {
		end = start + 2000
	}
	return content[start:end]
}
