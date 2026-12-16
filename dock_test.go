package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInterruptedUpgrade(t *testing.T) {
	for _, committed := range []bool{false, true} {
		home := t.TempDir()
		old := []byte("original settings\n")
		updated := []byte("migrated settings\n")
		gotState := journal{Current: release{part{"v8.1.28", digest([]byte("core"))}, part{"v1.29.8", digest([]byte("panel"))}}}
		trialID, _ := secret()
		expected := old
		if committed {
			gotState.Commit = trialID
			expected = updated
		}
		if err := saveJSON(filepath.Join(home, "versions.json"), gotState); err != nil {
			t.Fatal(err)
		}
		if err := saveJSON(filepath.Join(home, "trial.json"), trial{Commit: trialID, Config: old}); err != nil {
			t.Fatal(err)
		}
		if err := atomicWrite(filepath.Join(home, "config.yaml"), updated, 0600); err != nil {
			t.Fatal(err)
		}
		if err := recoverTrial(home); err != nil {
			t.Fatal(err)
		}
		if err := recoverTrial(home); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(home, "config.yaml"))
		if err != nil || !bytes.Equal(got, expected) {
			t.Fatal(committed, err)
		}
		if _, err := os.Stat(filepath.Join(home, "trial.json")); !os.IsNotExist(err) {
			t.Fatal("trial record not cleared")
		}
	}
}

func TestTargets(t *testing.T) {
	for _, c := range []struct{ platform, arch, suffix string }{{"windows", "amd64", "windows_amd64.zip"}, {"windows", "arm64", "windows_aarch64.zip"}, {"darwin", "arm64", "darwin_aarch64.tar.gz"}, {"darwin", "amd64", "darwin_amd64.tar.gz"}, {"android", "arm64", "linux_aarch64.tar.gz"}} {
		actual, e := target(c.platform, c.arch)
		if e != nil || actual != c.suffix {
			t.Fatal(c, actual, e)
		}
	}
	if _, e := target("android", "amd64"); e == nil {
		t.Fatal("Android x86 must not install ARM builds")
	}
	if compare("v8.1.10", "8.1.9") != 1 || compare("v8.1.10", "v8.1.10") != 0 || compare("v8.1.10", "v9.0.0") != -1 {
		t.Fatal("version ordering")
	}
}
func TestBoundedArchive(t *testing.T) {
	for _, compressedZip := range []bool{false, true} {
		for _, name := range []string{"../cli-proxy-api", "cli-proxy-api", "other/cli-proxy-api"} {
			var b bytes.Buffer
			if compressedZip {
				w := zip.NewWriter(&b)
				e, _ := w.Create(name)
				_, _ = e.Write([]byte("OK"))
				w.Close()
			} else {
				z := gzip.NewWriter(&b)
				w := tar.NewWriter(z)
				w.WriteHeader(&tar.Header{Name: name, Size: 2, Mode: 0755})
				w.Write([]byte("OK"))
				w.Close()
				z.Close()
			}
			out, e := unpack(b.Bytes(), "cli-proxy-api", compressedZip)
			if name == "cli-proxy-api" {
				if e != nil || string(out) != "OK" {
					t.Fatal(e)
				}
			} else if e == nil {
				t.Fatal("nested file accepted")
			}
		}
	}
	if _, e := readBounded(strings.NewReader("four"), 3); e == nil {
		t.Fatal("limit exceeded")
	}
}
func TestOfficialOnly(t *testing.T) {
	for _, raw := range []string{"http://github.com", "https://github.com.example.com/file", "https://github.com@localhost", "https://user@github.com/a", "https://github.com:8000", "https://127.0.0.1"} {
		u, _ := url.Parse(raw)
		if approvedURL(u) {
			t.Fatal(raw)
		}
	}
	if _, e := apiAsset("panel", []byte(`{"tag_name":"v1.2.3","assets":[{"name":"management.html","size":100}]}`)); e == nil {
		t.Fatal("accepted missing digest")
	}
	if _, e := apiAsset("panel", []byte(`{"tag_name":"v1.2.3/../x","assets":[]}`)); e == nil {
		t.Fatal("bad tag")
	}
}
func TestReleaseFallbackAndDigest(t *testing.T) {
	ver := "v8.1.30"
	name := filename("core", ver)
	hash := digest([]byte("official"))
	page := []byte(`<li><a href="` + releasePath("core", ver, name) + `">package</a><span>sha256:` + hash + `</span></li>`)
	get := func(_ context.Context, route string, _ int64, _ func(int64, int64)) ([]byte, *url.URL, error) {
		if strings.Contains(route, "api.github.com") {
			return nil, nil, errors.New("rate limit")
		}
		if strings.HasSuffix(route, "/latest") {
			u, _ := url.Parse("https://github.com/" + coreRepo + "/releases/tag/" + ver)
			return nil, u, nil
		}
		return page, nil, nil
	}
	a, err := latest(context.Background(), get, "core")
	if err != nil || a.Hash != hash || a.Name != name {
		t.Fatal(a, err)
	}
	bad := []byte(`<li><a href="` + releasePath("core", ver, name) + `">file</a></li><li>sha256:` + hash + `</li>`)
	if _, e := webAsset("core", ver, bad); e == nil {
		t.Fatal("used a different asset's digest")
	}
	d := t.TempDir()
	payload := []byte("<html><script></script></html>")
	spec := asset{"v1.2.3", "management.html", digest(payload), int64(len(payload))}
	if _, err := stage(d, "panel", spec, []byte("changed")); err == nil {
		t.Fatal("bad digest accepted")
	}
	if _, err := stage(d, "panel", spec, payload); err != nil {
		t.Fatal(err)
	}
	if _, err := stage(d, "core", asset{ver, name, digest(payload), int64(len(payload))}, payload); err == nil {
		t.Fatal("malformed archive")
	}
}
func TestConfigIsolation(t *testing.T) {
	home := t.TempDir()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err = initConfig(home, 0); err != nil {
		t.Fatal(err)
	}
	pass, _ := os.ReadFile(filepath.Join(home, "initial.key"))
	cfg, e := settings(home)
	if e != nil {
		t.Fatal(e)
	}
	if cfg.Server.Host != "127.0.0.1" || len(cfg.Access.APIKeys) != 1 || len(pass) < 40 || cfg.Management.Key != string(pass) || cfg.Management.Key == cfg.Access.APIKeys[0] {
		t.Fatal("unsafe defaults")
	}
	if err = changePort(home, listener.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatal("occupied port")
	}
	initConfig(home, 12345)
	again, _ := settings(home)
	if again.Management.Key != cfg.Management.Key || again.Server.Port != cfg.Server.Port {
		t.Fatal("overwrote existing configuration")
	}
}
func TestLocalSession(t *testing.T) {
	w := newWorker(context.Background(), t.TempDir(), "")
	if e := initConfig(w.home, 0); e != nil {
		t.Fatal(e)
	}
	c := control{addr: "127.0.0.1:29413", token: "test", mgr: w}
	for _, a := range []struct {
		verb, host, origin, key, body string
		code                          int
	}{
		{"GET", c.addr, "", "", "", 403}, {"GET", "example.com", "", "test", "", 403}, {"GET", c.addr, "", "test", "", 200},
		{"POST", c.addr, "https://example.net", "test", `{"action":"admin-key"}`, 403},
		{"POST", c.addr, "http://" + c.addr, "test", `{"action":"api-key","extra":1}`, 400},
		{"POST", c.addr, "http://" + c.addr, "test", `{"action":"api-key"}`, 200},
		{"POST", c.addr, "http://" + c.addr, "test", `{"action":"boot"}`, 400},
	} {
		endpoint := "/status"
		if a.verb == "POST" {
			endpoint = "/action"
		}
		req := httptest.NewRequest(a.verb, "http://"+a.host+endpoint, strings.NewReader(a.body))
		req.Header.Set("Origin", a.origin)
		req.Header.Set("X-Dock-Session", a.key)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		c.ServeHTTP(out, req)
		if out.Code != a.code {
			t.Fatal(a, out.Code)
		}
		if a.verb == "GET" && strings.Contains(out.Body.String(), "sk-dock-") {
			t.Fatal("key exposed in status")
		}
	}
}
func TestTransition(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprint("failure=", bad), func(t *testing.T) {
			w := newWorker(context.Background(), t.TempDir(), "")
			defer w.close()
			if err := initConfig(w.home, 0); err != nil {
				t.Fatal(err)
			}
			prev := release{part{"v8.1.27", digest([]byte("a"))}, part{"v1.29.7", digest([]byte("b"))}}
			next := release{part{"v8.1.28", digest([]byte("c"))}, prev.Panel}
			w.j = journal{Current: prev}
			calls := 0
			config := filepath.Join(w.home, "config.yaml")
			original, _ := os.ReadFile(config)
			w.launch = func(_ context.Context, home, native string, r release, _ int, _ bool) (*process, error) {
				calls++
				if bad && r == next {
					atomicWrite(config, []byte("damaged"), 0600)
					return nil, errors.New("failed startup")
				}
				p := &process{done: make(chan struct{})}
				p.terminate = func() { close(p.done) }
				return p, nil
			}
			if err := w.start(prev); err != nil {
				t.Fatal(err)
			}
			err := w.switchTo(next)
			if (err != nil) != bad || !w.child.alive() {
				t.Fatal("failed recovery", err)
			}
			if bad {
				if w.j.Current != prev || calls != 3 {
					t.Fatal("did not start last working version")
				}
				b, _ := os.ReadFile(config)
				if !bytes.Equal(b, original) {
					t.Fatal("configuration changed on failed update")
				}
			} else {
				if w.j.Current != next || *w.j.Previous != prev {
					t.Fatal("bad journal")
				}
				if e := w.operate("rollback", 0); e != nil || w.j.Current != prev {
					t.Fatal(e)
				}
				w.stop()
				if e := w.switchTo(next); e != nil || w.child.alive() {
					t.Fatal("stopped instance restarted")
				}
			}
		})
	}
}
