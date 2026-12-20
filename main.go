package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"time"

	"code-review-agent/internal/desk"
)

//go:embed all:web/dist
var assets embed.FS

//go:embed prompts/system.md
var initialPrompt string

func main() {
	if err := serve(); err != nil {
		log.Fatal(err)
	}
}

func serve() error {
	site, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	if _, err = fs.Stat(site, "index.html"); err != nil {
		return fmt.Errorf("请先运行 npm --prefix web ci 和 npm --prefix web run build 再编译")
	}
	dir := os.Getenv("REVIEW_DATA")
	if dir == "" {
		dir = "data"
	}
	auth, err := desk.LoadWebAuth("server.yaml")
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", auth.Port))
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	app, err := desk.Open(ctx, dir, initialPrompt)
	if err != nil {
		return err
	}
	defer app.Close()
	srv := http.Server{Handler: app.Handler(site, auth), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	// Remote workers have their own listener, never the admin API.
	if addr := os.Getenv("REVIEW_WORKER_ADDR"); addr != "" {
		cert, key := os.Getenv("REVIEW_TLS_CERT"), os.Getenv("REVIEW_TLS_KEY")
		if (cert == "") != (key == "") {
			return fmt.Errorf("请同时提供 REVIEW_TLS_CERT 和 REVIEW_TLS_KEY，或同时留空使用 HTTP")
		}
		worker, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		remote := http.Server{Handler: app.WorkerHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		defer remote.Close()
		go func() {
			var e error
			if cert == "" {
				e = remote.Serve(worker)
			} else {
				e = remote.ServeTLS(worker, cert, key)
			}
			if e != nil && e != http.ErrServerClosed {
				log.Printf("客户端服务: %v", e)
				stop()
			}
		}()
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-app.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	url := "http://" + ln.Addr().String() + "/"
	if os.Getenv("REVIEW_NO_BROWSER") == "" {
		cmd := "xdg-open"
		args := []string{url}
		switch runtime.GOOS {
		case "windows":
			cmd = "rundll32.exe"
			args = []string{"url.dll,FileProtocolHandler", url}
		case "darwin":
			cmd = "open"
		}
		go func() {
			if err := exec.Command(cmd, args...).Run(); err != nil {
				log.Printf("请在本机浏览器中打开 %s", url)
			}
		}()
	}
	if err = os.WriteFile(dir+"/打开工作台.url", []byte("[InternetShortcut]\r\nURL="+url+"\r\n"), 0600); err != nil {
		return err
	}
	defer os.Remove(dir + "/打开工作台.url")
	log.Printf("Review Desk · http://%s", ln.Addr())
	if err = srv.Serve(ln); err == http.ErrServerClosed {
		<-drained
		return nil
	}
	return err
}
