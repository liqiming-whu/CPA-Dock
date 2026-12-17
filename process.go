package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type process struct {
	cmd       *exec.Cmd
	done      chan struct{}
	terminate func()
}

func (p *process) alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}
func (p *process) stop() error {
	if !p.alive() {
		return nil
	}
	p.terminate()
	select {
	case <-p.done:
		return nil
	case <-time.After(5 * time.Second):
		return errors.New("内核未退出，已取消切换")
	}
}

var loopHTTP = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 1800 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func health(port int) bool {
	r, e := loopHTTP.Get("http://" + address(port) + "/healthz")
	if e != nil {
		return false
	}
	defer r.Body.Close()
	return r.StatusCode == 200
}
func panelMatches(port int, expected string) bool {
	r, e := loopHTTP.Get("http://" + address(port) + "/management.html")
	if e != nil {
		return false
	}
	defer r.Body.Close()
	body, e := readBounded(r.Body, maxPanel)
	return r.StatusCode == 200 && e == nil && digest(body) == expected
}
func childEnv(temp string) []string {
	// The plugin host needs a writable coordination lock even when it can
	// create shadow copies next to the library. Never depend on a shared cache.
	out := []string{"TEMP=" + temp, "TMP=" + temp, "TMPDIR=" + temp}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(k) {
		case "PATH", "SYSTEMROOT", "WINDIR", "HOME", "USERPROFILE", "LANG", "LC_ALL", "LOCALAPPDATA", "APPDATA", "HOMEDRIVE", "HOMEPATH", "SSL_CERT_FILE", "SSL_CERT_DIR", "ALL_PROXY", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ANDROID_ROOT", "ANDROID_DATA", "ANDROID_RUNTIME_ROOT", "ANDROID_TZDATA_ROOT", "EXTERNAL_STORAGE", "TZ":
			out = append(out, v)
		}
	}
	return out
}
func commandFor(home, nativeDir string, r release) *exec.Cmd {
	core := partPath("core", r.Core)
	panel := partPath("panel", r.Panel)
	var env []string
	var cmd *exec.Cmd
	if runtime.GOOS == "android" {
		base := filepath.Dir(home)
		inner := "/opt/cpa/"
		cmd = exec.Command(filepath.Join(nativeDir, "libproot.so"), "-0", "-r", filepath.Join(base, "rootfs"), "-b", "/dev", "-b", "/proc", "-b", "/sys", "-b", home+":/opt/cpa", "-w", "/opt/cpa", inner+core, "-config", "config.yaml", "-local-model")
		env = []string{"PROOT_LOADER=" + filepath.Join(nativeDir, "libproot_loader.so"), "PROOT_TMP_DIR=" + filepath.Join(base, "tmp"), "LD_LIBRARY_PATH=" + filepath.Join(base, "lib"), "PROOT_NO_SECCOMP=1", "PATH=/usr/local/bin:/usr/local/sbin:/usr/bin:/bin", "HOME=/opt/cpa", "TMPDIR=/tmp", "MANAGEMENT_STATIC_PATH=" + inner + panel, "LANG=C.UTF-8"}
	} else {
		cmd = exec.Command(filepath.Join(home, core), "-config", "config.yaml", "-local-model")
		env = append(childEnv(filepath.Join(home, "tmp")), "MANAGEMENT_STATIC_PATH="+filepath.Join(home, panel))
	}
	cmd.Dir = home
	cmd.Env = env
	// Never forward OAuth callback URLs, upstream keys or raw core logs to the browser.
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
func startCore(ctx context.Context, home, nativeDir string, r release, port int, usePanel bool) (*process, error) {
	if !validPair(r) {
		return nil, errors.New("版本记录不完整")
	}
	for kind, pt := range map[string]part{"core": r.Core, "panel": r.Panel} {
		if e := verifyFile(filepath.Join(home, partPath(kind, pt)), pt.Hash); e != nil {
			return nil, errors.New("组件缺失或校验失败，可从页面恢复内置版本")
		}
	}
	if err := portFree(port); err != nil {
		return nil, err
	}
	if runtime.GOOS != "android" {
		if err := os.MkdirAll(filepath.Join(home, "tmp"), 0700); err != nil {
			return nil, fmt.Errorf("无法创建实例临时目录：%w", err)
		}
	}
	cmd := commandFor(home, nativeDir, r)
	p := &process{cmd: cmd, done: make(chan struct{})}
	stop, closeHandle, err := spawnCore(cmd)
	if err != nil {
		return nil, fmt.Errorf("内核启动失败: %w", err)
	}
	p.terminate = stop
	go func() { _ = cmd.Wait(); closeHandle(); close(p.done) }()
	tick := time.NewTicker(220 * time.Millisecond)
	defer tick.Stop()
	wait := 25 * time.Second
	if runtime.GOOS == "android" {
		wait = 60 * time.Second
	}
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		select {
		case <-p.done:
			return nil, fmt.Errorf("内核提前退出 (%d)，请检查配置或恢复内置版本", cmd.ProcessState.ExitCode())
		case <-timeout.C:
			_ = p.stop()
			return nil, errors.New("未通过内核和管理页启动检查")
		case <-ctx.Done():
			_ = p.stop()
			return nil, ctx.Err()
		case <-tick.C:
			if health(port) && p.alive() && (!usePanel || panelMatches(port, r.Panel.Hash)) && p.alive() {
				return p, nil
			}
		}
	}
}
