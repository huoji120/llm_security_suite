package filequery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"main.go":           "package main\nfunc main() {\n\tsecretToken()\n\t// TODO fix\n}\n",
		"sub/util.go":       "package sub\nconst SecretToken = 1\n",
		"sub/deep/x.txt":    "deep secretToken text\n",
		".hidden/secret.go": "package hidden\nfunc secretToken() {}\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestListFiles(t *testing.T) {
	dir := fixture(t)
	entries, truncated, err := List(dir, ListArgs{})
	if err != nil || truncated || len(entries) != 5 {
		t.Fatalf("list default: %+v %v %v", entries, truncated, err)
	}
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.Path
	}
	if strings.Join(paths, ",") != "main.go,sub,sub/deep,sub/deep/x.txt,sub/util.go" {
		t.Fatalf("paths = %v", paths)
	}
	entries, _, err = List(dir, ListArgs{Pattern: "*.go"})
	if err != nil || len(entries) != 2 {
		t.Fatalf("pattern list: %+v %v", entries, err)
	}
	entries, _, err = List(dir, ListArgs{MaxDepth: 1})
	if err != nil || len(entries) != 4 {
		t.Fatalf("depth list: %+v %v", entries, err)
	}
	entries, truncated, err = List(dir, ListArgs{Limit: 1})
	if err != nil || !truncated || len(entries) != 1 {
		t.Fatalf("limit list: %+v %v %v", entries, truncated, err)
	}
	entries, _, err = List(dir, ListArgs{IncludeHidden: true})
	if err != nil || len(entries) != 7 {
		t.Fatalf("hidden list: %+v %v", entries, err)
	}
	if _, _, err := List(dir, ListArgs{Root: "../outside"}); err == nil {
		t.Fatal("escaping root accepted")
	}
	if _, err := DecodeList(`{"unknown":1}`); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestSearchContent(t *testing.T) {
	dir := fixture(t)
	hits, truncated, err := Search(dir, SearchArgs{Query: "secretTOKEN"})
	if err != nil || truncated || len(hits) != 3 {
		t.Fatalf("literal insensitive: %+v %v %v", hits, truncated, err)
	}
	for _, h := range hits {
		if strings.Contains(h.Path, ".hidden") {
			t.Fatalf("hidden dir searched: %+v", h)
		}
		if h.Line < 1 || h.Column < 1 || h.Snippet == "" {
			t.Fatalf("bad hit: %+v", h)
		}
	}
	hits, _, err = Search(dir, SearchArgs{Query: "secretToken", CaseSensitive: true})
	if err != nil || len(hits) != 2 {
		t.Fatalf("case sensitive: %+v %v", hits, err)
	}
	hits, _, err = Search(dir, SearchArgs{Query: `secretToken\(\)`, Mode: "regex"})
	if err != nil || len(hits) != 1 || hits[0].Path != "main.go" {
		t.Fatalf("regex: %+v %v", hits, err)
	}
	hits, _, err = Search(dir, SearchArgs{Query: "secretToken", Include: "sub/**/*.txt"})
	if err != nil || len(hits) != 1 || hits[0].Path != "sub/deep/x.txt" {
		t.Fatalf("include: %+v %v", hits, err)
	}
	hits, truncated, err = Search(dir, SearchArgs{Keyword: "secretToken", Limit: 1})
	if err != nil || !truncated || len(hits) != 1 {
		t.Fatalf("alias/limit: %+v %v %v", hits, truncated, err)
	}
	if _, _, err := Search(dir, SearchArgs{Query: "secretToken", Root: "../"}); err == nil {
		t.Fatal("escaping root accepted")
	}
	if _, err := DecodeSearch(`{"query":""}`); err == nil {
		t.Fatal("empty query accepted")
	}
	if _, err := DecodeSearch(`{"query":"x","mode":"regex"`); err == nil {
		t.Fatal("malformed json accepted")
	}
	if _, err := DecodeSearch(`{"query":"x","extra":1}`); err == nil {
		t.Fatal("unknown field accepted")
	}
}
