package repository

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func LocalRoot(dir string) bool {
	return filepath.IsAbs(dir) && filepath.Dir(filepath.Clean(dir)) != filepath.Clean(dir) && !strings.HasPrefix(dir, `\\`)
}
func SkipDir(name string) bool {
	switch name {
	case ".git", ".svn", ".hg", "node_modules", "vendor", ".venv", "venv", "env",
		"__pycache__", ".pytest_cache", ".mypy_cache", "dist", "build", "out",
		"target", "bin", "obj", ".gradle", ".idea", ".vscode", ".next", ".nuxt",
		".turbo", "coverage", ".terraform", "Pods", "DerivedData", "Debug",
		"Release", ".angular", "bower_components", ".parcel-cache":
		return true
	}
	return strings.HasPrefix(name, ".")
}

// skipFile reports generated artifacts that bloat manifests without helping
// review: minified bundles, source maps, lockfiles and compiled binaries.
func skipFile(name string) bool {
	lower := strings.ToLower(name)
	for _, ext := range []string{
		".min.js", ".min.css", ".map", ".lock", ".pyc", ".pyo", ".class",
		".jar", ".war", ".so", ".dylib", ".dll", ".exe", ".o", ".a", ".ko",
		".wasm", ".bin", ".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp",
		".woff", ".woff2", ".ttf", ".eot", ".mp4", ".mp3", ".zip", ".tar",
		".gz", ".bz2", ".xz", ".7z", ".rar", ".pdf", ".exe.config",
	} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	switch lower {
	case "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "poetry.lock",
		"cargo.lock", "composer.lock", "gemfile.lock", "pipfile.lock":
		return true
	}
	return false
}

// Only names, sizes and modification timestamps leave this function. No file
// body is opened here. The metadata fingerprint detects ordinary local edits.
func Manifest(ctx context.Context, dir string) (string, string, error) {
	if !LocalRoot(dir) {
		return "", "", errors.New("项目目录无效")
	}
	root, err := os.Stat(dir)
	if err != nil || !root.IsDir() {
		return "", "", errors.New("项目目录不存在")
	}
	hash := sha256.New()
	var list strings.Builder
	count := 0
	var skippedDirs, skippedFiles int
	// Walk one top-level entry at a time so the quota error can name the exact
	// subtree to exclude instead of a generic hint.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", err
	}
	skippedRootFiles := 0
	over := error(nil)
	perTree := func(root string) error {
		t := 0
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				if SkipDir(d.Name()) {
					skippedDirs++
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || skipFile(d.Name()) || strings.HasSuffix(strings.ToLower(d.Name()), ".env") {
				skippedFiles++
				return nil
			}
			rel, e := filepath.Rel(dir, p)
			if e != nil {
				return e
			}
			st, e := d.Info()
			if e != nil {
				return e
			}
			count++
			t++
			if count > 200000 {
				return fmt.Errorf("项目包含 %d 个文件，超出 200,000 上限；子目录 %s 已含 %d 个文件，建议按子目录拆分项目（当前已自动跳过 %d 个约定产物目录和 %d 个生成文件）",
					count, filepath.ToSlash(root), t, skippedDirs, skippedFiles)
			}
			fmt.Fprintf(hash, "%s\x00%d\x00%d\n", rel, st.Size(), st.ModTime().UnixNano())
			if list.Len()+len(rel)+30 < 10000 {
				fmt.Fprintf(&list, "%s (%d bytes)\n", filepath.ToSlash(rel), st.Size())
			}
			return nil
		})
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() {
			if SkipDir(e.Name()) {
				skippedDirs++
				continue
			}
			if over = perTree(p); over != nil {
				break
			}
		} else if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && !skipFile(e.Name()) && !strings.HasSuffix(strings.ToLower(e.Name()), ".env") {
			st, e2 := e.Info()
			if e2 != nil {
				return "", "", e2
			}
			count++
			rel := e.Name()
			fmt.Fprintf(hash, "%s\x00%d\x00%d\n", rel, st.Size(), st.ModTime().UnixNano())
			if list.Len()+len(rel)+30 < 10000 {
				fmt.Fprintf(&list, "%s (%d bytes)\n", filepath.ToSlash(rel), st.Size())
			}
		} else {
			skippedRootFiles++
		}
	}
	err = over
	skippedFiles += skippedRootFiles
	if err != nil {
		return "", "", err
	}
	suffix := ""
	if skippedDirs > 0 || skippedFiles > 0 {
		suffix = fmt.Sprintf("（已自动跳过 %d 个约定产物目录和 %d 个生成文件）", skippedDirs, skippedFiles)
	}
	return fmt.Sprintf("源码保留在客户端，尚未读取任何文件正文。项目包含 %d 个文件%s。以下为部分路径，使用 read 读取文件或目录，Python 在客户端项目目录直接执行（无沙箱）：\n%s", count, suffix, list.String()), fmt.Sprintf("%x", hash.Sum(nil)), nil
}
