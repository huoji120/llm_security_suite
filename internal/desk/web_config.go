package desk

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// LoadWebAuth reads operator-managed settings. Never generate, rewrite or log credentials.
func LoadWebAuth(path string) (*WebAuth, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("无法读取服务端配置（需要 port、username 和 password）：%w", err)
	}
	defer file.Close()
	var cfg struct {
		Port     int    `yaml:"port"`
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	}
	dec := yaml.NewDecoder(file)
	dec.KnownFields(true)
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("%s 格式错误，仅支持 port、username、password", path)
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("%s 的 port 必须在 1 到 65535 之间", path)
	}
	if !text(cfg.Username, 128) || cfg.Username != strings.TrimSpace(cfg.Username) || strings.ContainsAny(cfg.Username, "\r\n\x00") ||
		!text(cfg.Password, 4096) || strings.ContainsAny(cfg.Password, "\r\n\x00") {
		return nil, fmt.Errorf("%s 需要有效、非空的 username 和 password", path)
	}
	return &WebAuth{
		Port: strconv.Itoa(cfg.Port), username: cfg.Username, digest: sha256.Sum256([]byte(cfg.Password)),
		challenges: make(map[string]challenge), sessions: make(map[string]time.Time),
	}, nil
}
