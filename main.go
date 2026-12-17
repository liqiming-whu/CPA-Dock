package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type control struct {
	mgr         *worker
	addr, token string
	exit        func()
}
type operation struct {
	Action string `json:"action"`
	Port   int    `json:"port"`
}

func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func (c *control) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if r.Host != c.addr {
		http.Error(w, "仅支持本机访问", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+c.addr {
		http.Error(w, "来源不符", 403)
		return
	}
	if r.Method == "GET" {
		assets := map[string]string{"/": "web/index.html", "/app.css": "web/app.css", "/app.js": "web/app.js", "/mark.svg": "web/mark.svg"}
		if name, ok := assets[r.URL.Path]; ok {
			b, err := frontend.ReadFile(name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			types := map[string]string{".css": "text/css", ".html": "text/html", ".js": "text/javascript", ".svg": "image/svg+xml"}
			h.Set("Content-Type", types[filepath.Ext(name)]+"; charset=utf-8")
			_, _ = w.Write(b)
			return
		}
	}
	if c.token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Dock-Session")), []byte(c.token)) != 1 {
		jsonOut(w, 403, "请重新打开 CPA Dock")
		return
	}
	if r.Method == "GET" && r.URL.Path == "/status" {
		jsonOut(w, 200, c.mgr.status())
		return
	}
	if r.Method != "POST" || r.URL.Path != "/action" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Origin") != "http://"+c.addr || strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		jsonOut(w, 403, "请求无效")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	dec.DisallowUnknownFields()
	var req operation
	if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
		jsonOut(w, 400, "操作参数错误")
		return
	}
	switch req.Action {
	case "api-key", "admin-key":
		var value string
		if req.Action == "api-key" {
			cfg, e := settings(c.mgr.home)
			if e == nil && len(cfg.Access.APIKeys) > 0 {
				value = cfg.Access.APIKeys[0]
			}
		} else {
			b, e := os.ReadFile(filepath.Join(c.mgr.home, "initial.key"))
			if e == nil && hexHash.Match(b) {
				value = string(b)
			}
		}
		if value == "" {
			jsonOut(w, 404, "未找到密钥，请检查本实例的配置")
			return
		}
		jsonOut(w, 200, value)
	case "quit":
		jsonOut(w, 200, "ok")
		c.exit()
	case "start", "stop", "restart", "port", "check", "core", "panel", "rollback", "restore", "plugins-on", "plugins-off":
		if !c.mgr.begin(req.Action, req.Port) {
			jsonOut(w, 409, "有操作正在进行")
			return
		}
		jsonOut(w, 202, "ok")
	default:
		jsonOut(w, 400, "操作不支持")
	}
}

var noOpen bool

func main() {
	if err := run(); err != nil {
		reportFailure(err.Error())
		os.Exit(1)
	}
}
func reportFailure(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	if runtime.GOOS != "android" && !noOpen {
		showError(msg)
	}
}

var sessionURL = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}/#[a-f0-9]{64}$`)

func run() error {
	var data, native string
	var port int
	var ver bool
	flag.StringVar(&data, "data", "", "独立数据目录")
	flag.StringVar(&native, "native-dir", "", "Android nativeLibraryDir")
	flag.IntVar(&port, "port", 0, "首次启动的代理端口")
	flag.BoolVar(&noOpen, "no-open", false, "不自动打开浏览器")
	flag.BoolVar(&ver, "version", false, "显示启动器版本")
	flag.Parse()
	if ver {
		fmt.Println("CPA Dock", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	if data == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		if runtime.GOOS == "windows" && os.Getenv("LOCALAPPDATA") != "" {
			base = os.Getenv("LOCALAPPDATA")
		}
		data = filepath.Join(base, "CPA-Dock")
	}
	data, err := filepath.Abs(data)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(data, 0700); err != nil {
		return err
	}
	session := filepath.Join(data, "session.url")
	unlock, err := lockData(filepath.Join(data, "run.lock"))
	if err != nil {
		for n := 0; n < 20; n++ {
			if b, e := os.ReadFile(session); e == nil && sessionURL.Match(b) {
				if runtime.GOOS == "android" || noOpen {
					return errors.New("此实例已经在运行")
				}
				return openBrowser(string(b))
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.New("实例已启动或数据目录不可写")
	}
	defer unlock()
	if runtime.GOOS == "android" {
		if native == "" {
			return errors.New("Android 缺少运行环境")
		}
		prepareResolver(data)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	key, err := secret()
	if err != nil {
		return err
	}
	addr := ln.Addr().String()
	link := "http://" + addr + "/#" + key
	if err = atomicWrite(session, []byte(link), 0600); err != nil {
		return err
	}
	defer os.Remove(session)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if runtime.GOOS == "android" {
		// A killed service cannot notify its child. Stop the local controller
		// and the associated core if Android has reparented the controller.
		parent := os.Getppid()
		go func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if os.Getppid() != parent || parent <= 1 {
						cancel()
						return
					}
				}
			}
		}()
	}
	mgr := newWorker(ctx, filepath.Join(data, "instance"), native)
	ctrl := &control{mgr: mgr, addr: addr, token: key, exit: cancel}
	srv := &http.Server{Handler: ctrl, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	done := make(chan error, 1)
	mgr.begin("boot", port)
	go func() { done <- srv.Serve(ln) }()
	if runtime.GOOS == "android" {
		fmt.Println(link)
	} else if !noOpen {
		if err = openBrowser(link); err != nil {
			reportFailure("无法打开浏览器，请设置默认浏览器后重新启动。")
			cancel()
		}
	}
	select {
	case <-ctx.Done():
	case err = <-done:
		cancel()
	}
	end, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	_ = srv.Shutdown(end)
	mgr.close()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
func prepareResolver(data string) {
	b, _ := os.ReadFile(filepath.Join(data, "rootfs", "etc", "resolv.conf"))
	var servers []string
	for _, line := range strings.Split(string(b), "\n") {
		words := strings.Fields(line)
		if len(words) == 2 && words[0] == "nameserver" && net.ParseIP(words[1]) != nil {
			servers = append(servers, net.JoinHostPort(words[1], "53"))
		}
	}
	if len(servers) > 0 {
		net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			var err error
			for _, v := range servers {
				var conn net.Conn
				conn, err = d.DialContext(ctx, network, v)
				if err == nil {
					return conn, nil
				}
			}
			return nil, err
		}}
	}
}
