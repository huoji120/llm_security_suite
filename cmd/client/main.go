package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"code-review-agent/internal/reviewclient"
)

func main() {
	var cfg reviewclient.Config
	host, _ := os.Hostname()
	flag.StringVar(&cfg.Server, "server", "", "工作台地址 http://主机:端口 或 https://主机:端口")
	flag.StringVar(&cfg.Password, "password", "", "客户端连接密码，也可使用 REVIEW_CLIENT_PASSWORD 环境变量")
	flag.StringVar(&cfg.Name, "name", host, "上线名称，默认本机名称")
	flag.StringVar(&cfg.Python, "python", "", "外部 Python 可执行文件，默认 python3 或 python；模型代码以当前用户运行，无沙箱")
	flag.Func("local", "授权本地目录：别名=路径，可重复；Git 仓库由服务端项目配置指定", func(s string) error {
		name, path, ok := strings.Cut(s, "=")
		if !ok || name == "" || path == "" {
			return errors.New("请使用 别名=路径")
		}
		full, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		p := reviewclient.Project{}
		p.Name = name
		p.Type = "local"
		p.Path = full
		cfg.Projects = append(cfg.Projects, p)
		return nil
	})
	flag.Parse()
	if cfg.Password == "" {
		cfg.Password = os.Getenv("REVIEW_CLIENT_PASSWORD")
	}
	if cfg.Server == "" || cfg.Password == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		log.Fatal(err)
	}
	client, err := reviewclient.New(cfg, filepath.Join(cache, "review-desk"))
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err = client.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
