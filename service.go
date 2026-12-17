package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

type display struct {
	Version      string `json:"version"`
	Platform     string `json:"platform"`
	Data         string `json:"data"`
	Running      bool   `json:"running"`
	Port         int    `json:"port"`
	Started      int64  `json:"started"`
	Core         string `json:"core"`
	Panel        string `json:"panel"`
	Previous     string `json:"previous"`
	LatestCore   string `json:"latestCore"`
	LatestPanel  string `json:"latestPanel"`
	Checked      int64  `json:"checked"`
	CanCore      bool   `json:"canCore"`
	CanPanel     bool   `json:"canPanel"`
	PanelEnabled bool   `json:"panelEnabled"`
	PluginsOn    *bool  `json:"pluginsEnabled"`
	Busy         string `json:"busy"`
	Note         string `json:"note"`
	Failure      string `json:"error"`
	Percent      int    `json:"percent"`
}
type worker struct {
	ctx             context.Context
	home, nativeDir string
	get             fetcher
	launch          func(context.Context, string, string, release, int, bool) (*process, error)
	// Only one task at a time owns the following fields. Status readers see a copy.
	j         journal
	available manifest
	child     *process
	mu        sync.Mutex
	view      display
	observed  *process
	idle      sync.WaitGroup
	closing   bool
	retried   bool
}

func newWorker(ctx context.Context, home, nativeDir string) *worker {
	return &worker{ctx: ctx, home: home, nativeDir: nativeDir, get: fetch, launch: startCore,
		view: display{Version: version, Platform: runtime.GOOS + " / " + runtime.GOARCH, Data: home, Percent: -1}}
}
func (w *worker) status() display {
	w.mu.Lock()
	v := w.view
	v.Running = w.observed.alive()
	if !v.Running && v.Busy == "" && w.observed != nil && v.Failure == "" {
		v.Failure = "内核已退出，请检查端口或配置后重试"
	}
	w.mu.Unlock()
	// The upstream panel can also edit this setting while Dock is open.
	if v.Core != "" && v.Busy == "" {
		if cfg, err := settings(w.home); err == nil {
			v.PluginsOn = &cfg.Plugins.Enabled
		}
	}
	return v
}
func (w *worker) note(text string, pct int) {
	w.mu.Lock()
	w.view.Note = text
	w.view.Percent = pct
	w.mu.Unlock()
}
func (w *worker) publish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.observed = w.child
	v := &w.view
	v.Core = w.j.Current.Core.Version
	v.Panel = w.j.Current.Panel.Version
	v.Previous = ""
	if prev := w.j.Previous; prev != nil && *prev != w.j.Current {
		v.Previous = prev.Core.Version + " / " + prev.Panel.Version
	}
	v.LatestCore = w.available.Core.Version
	v.LatestPanel = w.available.Panel.Version
	v.CanCore = compare(v.LatestCore, v.Core) > 0
	v.CanPanel = compare(v.LatestPanel, v.Panel) > 0
}
func (w *worker) start(r release) error {
	if w.child.alive() {
		return nil
	}
	cfg, e := settings(w.home)
	if e != nil {
		return e
	}
	w.mu.Lock()
	w.view.Port = cfg.Server.Port
	w.view.PanelEnabled = !cfg.Management.Disable
	w.mu.Unlock()
	w.child, e = w.launch(w.ctx, w.home, w.nativeDir, r, cfg.Server.Port, !cfg.Management.Disable)
	if e == nil {
		w.mu.Lock()
		w.view.Started = time.Now().UnixMilli()
		w.mu.Unlock()
	}
	w.publish()
	if e == nil && runtime.GOOS == "android" {
		go w.watchCore(w.child)
	}
	return e
}

// Android can reclaim the PRoot process without stopping the foreground
// service. Wait on the actual process, with no polling or periodic wakeups.
func (w *worker) watchCore(p *process) {
	select {
	case <-w.ctx.Done():
		return
	case <-p.done:
	}
	if p.cmd.ProcessState == nil || p.cmd.ProcessState.Success() {
		return
	}
	select {
	case <-w.ctx.Done():
	case <-time.After(3 * time.Second):
		w.recoverCore(p)
	}
}

func (w *worker) recoverCore(p *process) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.retried || w.observed != p || p.alive() || w.ctx.Err() != nil || w.closing || w.view.Busy != "" || w.isPaused() {
		return false
	}
	w.retried = true // One automatic attempt per controller, never a crash loop.
	return w.beginLocked("recover", 0)
}
func (w *worker) stop() error {
	if err := w.child.stop(); err != nil {
		return err
	}
	w.child = nil
	w.publish()
	return nil
}

type trial struct {
	Commit string `json:"commit"`
	Config []byte `json:"config"`
}

// A newly started CPA can migrate YAML before it is healthy. Commit the version
// pointer only after probing it. On an interrupted switch restore only this YAML,
// never the OAuth directory or refreshed user credentials.
func recoverTrial(home string) error {
	file := filepath.Join(home, "trial.json")
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved trial
	if json.Unmarshal(b, &saved) != nil || !hexHash.MatchString(saved.Commit) || len(saved.Config) == 0 {
		return errors.New("试启动记录不完整，已保留原配置，请检查数据目录")
	}
	var j journal
	current, err := os.ReadFile(filepath.Join(home, "versions.json"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if json.Unmarshal(current, &j) != nil || !validPair(j.Current) || j.Commit != saved.Commit {
		if err := atomicWrite(filepath.Join(home, "config.yaml"), saved.Config, 0600); err != nil {
			return err
		}
	}
	return os.Remove(file)
}

func (w *worker) readState(port int) error {
	for _, sub := range []string{"oauth", "plugins", "objects"} {
		if err := os.MkdirAll(filepath.Join(w.home, sub), 0700); err != nil {
			return err
		}
	}
	if err := recoverTrial(w.home); err != nil {
		return err
	}
	if err := initConfig(w.home, port); err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(w.home, "versions.json"))
	if os.IsNotExist(err) {
		w.note("正在准备内置内核与管理面板…", -1)
		r, e := loadBundle(w.home)
		if e != nil {
			return e
		}
		w.j = journal{Current: r, DockVersion: version}
		if err = saveJSON(filepath.Join(w.home, "versions.json"), w.j); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		var j journal
		if json.Unmarshal(b, &j) != nil || !validPair(j.Current) || (j.Previous != nil && !validPair(*j.Previous)) {
			return errors.New("版本记录损坏，请恢复内置版本")
		}
		w.j = j
	}
	w.publish()
	return nil
}
func (w *worker) check() error {
	w.note("正在查询内核与管理面板的稳定版…", -1)
	type result struct {
		kind string
		a    asset
		err  error
	}
	answers := make(chan result, 2)
	for _, k := range []string{"core", "panel"} {
		go func(kind string) { a, e := latest(w.ctx, w.get, kind); answers <- result{kind, a, e} }(k)
	}
	var errs []error
	w.available = manifest{}
	for n := 0; n < 2; n++ {
		ans := <-answers
		if ans.kind == "core" {
			w.available.Core = ans.a
		} else {
			w.available.Panel = ans.a
		}
		if ans.err != nil {
			label := "内核"
			if ans.kind == "panel" {
				label = "面板"
			}
			errs = append(errs, fmt.Errorf("%s检查失败：%w", label, ans.err))
		}
	}
	w.publish()
	w.mu.Lock()
	w.view.Checked = time.Now().UnixMilli()
	ready := w.view.CanCore || w.view.CanPanel
	w.mu.Unlock()
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if ready {
		w.note("有可用更新。切换版本时服务会短暂重启。", -1)
	} else {
		w.note("已是最新稳定版", -1)
	}
	return nil
}
func (w *worker) update(kind string) error {
	candidate := w.j.Current
	a, dst := w.available.Core, &candidate.Core
	if kind == "panel" {
		a, dst = w.available.Panel, &candidate.Panel
	}
	if !validPair(candidate) || compare(a.Version, dst.Version) <= 0 {
		return errors.New("没有可用的新版本，请重新检查更新")
	}
	w.note("正在下载 "+a.Name, 0)
	p, err := pull(w.ctx, w.get, w.home, kind, a, func(n, total int64) {
		if total < 1 {
			total = a.Size
		}
		percent := -1
		if total > 0 {
			percent = int(n * 100 / total)
		}
		w.note(fmt.Sprintf("正在下载 %s · %.1f MB", a.Version, float64(n)/(1024*1024)), percent)
	})
	if err != nil {
		return err
	}
	*dst = p
	return w.switchTo(candidate)
}
func (w *worker) switchTo(next release) error {
	return w.tryChange(next, w.child.alive(), nil)
}

// Reuse the same crash-recoverable transaction for version and plugin changes.
// Read the config only once the previous process has finished writing it.
func (w *worker) tryChange(next release, keepRunning bool, edit func([]byte) ([]byte, error)) error {
	if !validPair(next) {
		return errors.New("没有可用的目标版本")
	}
	prior := w.j.Current
	was := w.child.alive()
	w.note("校验已通过，正在尝试启动目标版本…", -1)
	if err := w.stop(); err != nil {
		return err
	}
	configName := filepath.Join(w.home, "config.yaml")
	cfg, err := os.ReadFile(configName)
	if err != nil {
		if (was || keepRunning) && w.ctx.Err() == nil {
			return errors.Join(err, w.start(prior))
		}
		return err
	}
	updated := cfg
	if edit != nil {
		updated, err = edit(cfg)
		if err != nil {
			if (was || keepRunning) && w.ctx.Err() == nil {
				return errors.Join(err, w.start(prior))
			}
			return err
		}
	}
	marker, err := secret()
	if err == nil {
		err = saveJSON(filepath.Join(w.home, "trial.json"), trial{Commit: marker, Config: cfg})
	}
	if err != nil {
		if (was || keepRunning) && w.ctx.Err() == nil {
			return errors.Join(err, w.start(prior))
		}
		return err
	}
	newState := journal{Current: next, Commit: marker, DockVersion: version}
	if validPair(prior) && prior != next {
		newState.Previous = &prior
	} else {
		newState.Previous = w.j.Previous
	}
	if !bytes.Equal(cfg, updated) {
		err = atomicWrite(configName, updated, 0600)
	}
	if err == nil {
		err = w.start(next)
	}
	if err == nil {
		if !keepRunning {
			err = w.stop()
		}
		if err == nil {
			err = saveJSON(filepath.Join(w.home, "versions.json"), newState)
		}
	}
	if err != nil {
		if stopErr := w.stop(); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		if restoreErr := atomicWrite(configName, cfg, 0600); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		_ = os.Remove(filepath.Join(w.home, "trial.json"))
		if (was || keepRunning) && w.ctx.Err() == nil {
			if e := w.start(prior); e != nil {
				return fmt.Errorf("切换失败 (%v)，重新启动原版本也失败：%w", err, e)
			}
		}
		return fmt.Errorf("已撤销版本切换：%w", err)
	}
	w.j = newState
	w.publish()
	_ = os.Remove(filepath.Join(w.home, "trial.json"))
	w.note("已通过启动检查，版本切换完成", -1)
	return nil
}

// Consider bundled components once per launcher upgrade. Don't undo an
// intentional rollback on the next boot or downgrade a newer online update.
func (w *worker) upgradeBundle() error {
	r, err := loadBundle(w.home)
	if err != nil {
		return errors.Join(err, w.start(w.j.Current))
	}
	next := w.j.Current
	if compare(r.Core.Version, next.Core.Version) > 0 {
		next.Core = r.Core
	}
	if compare(r.Panel.Version, next.Panel.Version) > 0 {
		next.Panel = r.Panel
	}
	var edit func([]byte) ([]byte, error)
	if w.j.DockVersion == "" {
		edit = func(raw []byte) ([]byte, error) { return migratePlugins(w.home, raw) }
	}
	if err := w.tryChange(next, true, edit); err != nil {
		return err
	}
	w.note("已检查内置版本，保留原有账号与端口", -1)
	return nil
}

func (w *worker) operate(action string, port int) error {
	switch action {
	case "boot":
		if err := w.readState(port); err != nil {
			return err
		}
		if w.isPaused() {
			w.note("内核已手动停止，点击启动即可恢复", -1)
			return nil
		}
		fallthrough
	case "start":
		if validPair(w.j.Current) && (w.j.DockVersion == "" || compare(version, w.j.DockVersion) > 0) {
			err := w.upgradeBundle()
			if w.child.alive() {
				return errors.Join(err, w.markPaused(false))
			}
			return err
		}
		w.note("正在启动并检查内核…", -1)
		if err := w.start(w.j.Current); err != nil {
			return err
		}
		if err := w.markPaused(false); err != nil {
			return err
		}
		w.note("本机服务已就绪", -1)
	case "stop":
		if err := w.stop(); err != nil {
			return err
		}
		if err := w.markPaused(true); err != nil {
			return err
		}
		w.note("内核已停止，控制台仍可使用", -1)
	case "recover":
		w.note("内核意外退出，正在尝试恢复…", -1)
		if err := w.start(w.j.Current); err != nil {
			return err
		}
		w.note("内核已恢复。若锁屏后仍断连，请检查后台保活设置", -1)
	case "plugins-on", "plugins-off":
		enable := action == "plugins-on"
		if err := w.tryChange(w.j.Current, w.child.alive(), func(raw []byte) ([]byte, error) {
			return pluginConfig(raw, enable)
		}); err != nil {
			return err
		}
		if enable {
			w.note("插件系统已开启，请在插件管理中选择可信插件", -1)
		} else {
			w.note("插件系统已关闭，已安装的插件文件会保留", -1)
		}
	case "restart":
		if err := w.stop(); err != nil {
			return err
		}
		return w.operate("start", 0)
	case "check":
		return w.check()
	case "core", "panel":
		return w.update(action)
	case "restore":
		w.note("正在校验随应用提供的版本…", -1)
		r, e := loadBundle(w.home)
		if e != nil {
			return e
		}
		return w.switchTo(r)
	case "rollback":
		if w.j.Previous == nil {
			return errors.New("还没有可回退的版本")
		}
		return w.switchTo(*w.j.Previous)
	case "port":
		if w.child.alive() {
			return errors.New("请先停止内核，再改端口")
		}
		if err := changePort(w.home, port); err != nil {
			return err
		}
		w.mu.Lock()
		w.view.Port = port
		w.mu.Unlock()
		w.note("端口已保存，点击启动内核即可生效", -1)
	default:
		return errors.New("未知操作")
	}
	return nil
}

// A sticky Android service can be recreated even after the user stopped the
// core but kept the console open. Never interpret that as a new start request.
func (w *worker) isPaused() bool {
	if runtime.GOOS != "android" {
		return false
	}
	_, err := os.Stat(filepath.Join(w.home, "core.paused"))
	return !os.IsNotExist(err)
}

func (w *worker) markPaused(paused bool) error {
	if runtime.GOOS != "android" {
		return nil
	}
	path := filepath.Join(w.home, "core.paused")
	if paused {
		return atomicWrite(path, []byte("stopped\n"), 0600)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
func (w *worker) begin(action string, port int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.beginLocked(action, port)
}
func (w *worker) beginLocked(action string, port int) bool {
	if w.closing || w.view.Busy != "" {
		return false
	}
	w.view.Busy = action
	w.view.Failure = ""
	w.view.Percent = -1
	w.idle.Add(1)
	go func() {
		defer w.idle.Done()
		err := w.operate(action, port)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.view.Busy = ""
		w.view.Percent = -1
		if err != nil {
			w.view.Failure = err.Error()
			w.view.Note = ""
		}
	}()
	return true
}
func (w *worker) close() { w.mu.Lock(); w.closing = true; w.mu.Unlock(); w.idle.Wait(); _ = w.stop() }
