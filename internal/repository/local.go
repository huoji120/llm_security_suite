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
	case ".git", "node_modules", "vendor", ".venv", "venv", "__pycache__", "dist", "build", "target":
		return true
	}
	return strings.HasPrefix(name, ".")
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
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == dir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if SkipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(strings.ToLower(d.Name()), ".env") {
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
		if count > 200000 {
			return errors.New("项目文件过多，请选择较小目录")
		}
		fmt.Fprintf(hash, "%s\x00%d\x00%d\n", rel, st.Size(), st.ModTime().UnixNano())
		if list.Len()+len(rel)+30 < 10000 {
			fmt.Fprintf(&list, "%s (%d bytes)\n", filepath.ToSlash(rel), st.Size())
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("源码保留在客户端，尚未读取任何文件正文。项目包含 %d 个文件。以下为部分路径，使用 read 读取文件或目录，Python 在客户端项目目录直接执行（无沙箱）：\n%s", count, list.String()), fmt.Sprintf("%x", hash.Sum(nil)), nil
}
