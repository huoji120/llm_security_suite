package reviewclient

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// A local operator can type a project path directly. For a remote controller,
// the launch directory (or explicit local roots) bounds the whole workspace.
func (c *Client) setWorkspace(host string) error {
	if net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost") {
		return nil
	}
	for _, p := range c.cfg.Projects {
		if p.Type == "local" {
			c.roots = append(c.roots, filepath.Clean(p.Path))
		}
	}
	if len(c.roots) == 0 {
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		c.roots = []string{dir}
	}
	return nil
}

func (c *Client) directoryStatus(raw string) string {
	dir := filepath.Clean(raw)
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || strings.HasPrefix(dir, `\\`) || strings.ContainsAny(raw, "\x00\r\n") {
		return "invalid"
	}
	if len(c.roots) > 0 {
		inside := false
		for _, root := range c.roots {
			rel, err := filepath.Rel(root, dir)
			if err == nil && filepath.Dir(root) != root && filepath.IsLocal(rel) {
				inside = true
				break
			}
		}
		if !inside {
			return "outside"
		}
	}
	// Check each component without following links or listing the directory.
	volume := filepath.VolumeName(dir)
	cur := volume + string(filepath.Separator)
	for _, name := range strings.Split(strings.TrimPrefix(dir, cur), string(filepath.Separator)) {
		if strings.HasPrefix(name, ".") || !filepath.IsLocal(name) {
			return "invalid"
		}
		cur = filepath.Join(cur, name)
		st, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return "missing"
		}
		if err != nil {
			return "denied"
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "invalid"
		}
		if !st.IsDir() {
			return "file"
		}
	}
	return "ok"
}
