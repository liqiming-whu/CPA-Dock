package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCoreRecoveryBoundaries(t *testing.T) {
	w := newWorker(context.Background(), t.TempDir(), "")
	defer w.close()
	if err := initConfig(w.home, 18181); err != nil {
		t.Fatal(err)
	}
	w.launch = func(context.Context, string, string, release, int, bool) (*process, error) {
		p := &process{done: make(chan struct{})}
		p.terminate = func() { close(p.done) }
		return p, nil
	}
	if err := w.start(w.j.Current); err != nil {
		t.Fatal(err)
	}
	p := w.child
	if w.recoverCore(p) || w.stop() != nil || w.recoverCore(p) {
		t.Fatal("recovery started for a live or manually stopped core")
	}
	if err := w.start(w.j.Current); err != nil {
		t.Fatal(err)
	}
	w.child.terminate()
	if w.recoverCore(p) || !w.recoverCore(w.child) {
		t.Fatal("recovery must match the current process")
	}
	w.idle.Wait()
	if !w.status().Running {
		t.Fatal("recovery failed")
	}
	w.child.terminate()
	if w.recoverCore(w.child) {
		t.Fatal("repeated restart after another failure")
	}
}

func TestPluginDefaultMigration(t *testing.T) {
	home := t.TempDir()
	legacy := []byte("plugins:\n  enabled: false\n  dir: \"./plugins\"\n")
	if err := os.Mkdir(filepath.Join(home, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace(legacy, []byte("false"), []byte("true"), 1)
	if got, err := migratePlugins(home, legacy); err != nil || !bytes.Equal(got, want) {
		t.Fatal("missed stock configuration")
	}
	for _, raw := range [][]byte{
		bytes.Replace(legacy, []byte("false"), []byte("false # keep off"), 1),
		bytes.Replace(legacy, []byte("./plugins"), []byte("./custom"), 1),
		append(bytes.Clone(legacy), "  configs: {}\n"...),
		[]byte("plugins: {enabled: false, dir: ./plugins}\n"),
		[]byte("plugins: [broken"),
	} {
		if got, err := migratePlugins(home, raw); err != nil || !bytes.Equal(raw, got) {
			t.Fatalf("unexpected change to custom settings %q", raw)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "plugins", "existing"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, _ := migratePlugins(home, legacy); !bytes.Equal(legacy, got) {
		t.Fatal("enabled existing libraries without consent")
	}
	if err := initConfig(home, 18181); err != nil {
		t.Fatal(err)
	}
	if cfg, err := settings(home); err != nil || cfg.Plugins.Enabled {
		t.Fatal("regenerated configuration auto-loaded existing files")
	}
}

func TestPluginFlagOnly(t *testing.T) {
	original := []byte("# header\r\nplugins:\r\n  enabled: false  # flag\r\n  configs:\r\n    abc:\r\n      enabled: false\r\n")
	updated, err := pluginConfig(original, true)
	if err != nil || !bytes.Equal(updated, bytes.Replace(original, []byte("false"), []byte("true"), 1)) {
		t.Fatal("other options or formatting changed", err)
	}
	for _, raw := range []string{"other: 42\n", "plugins:\n  dir: foo\n"} {
		if _, err := pluginConfig([]byte(raw), true); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"plugins: true", "plugins: {enabled: false}", "plugins:\n  enabled: &aliased false\nother: *aliased\n"} {
		if _, err := pluginConfig([]byte(raw), true); err == nil {
			t.Fatal("accepted ambiguous configuration", raw)
		}
	}
}

func TestPluginFailureRevertsConfigAndKeepsRollback(t *testing.T) {
	w := newWorker(context.Background(), t.TempDir(), "")
	defer w.close()
	if err := initConfig(w.home, 18181); err != nil {
		t.Fatal(err)
	}
	prev := release{part{"v8.1.28", digest([]byte("old"))}, part{"v1.29.8", digest([]byte("panel"))}}
	current := release{part{"v8.1.29", digest([]byte("new"))}, prev.Panel}
	w.j = journal{DockVersion: version, Current: current, Previous: &prev}
	reject := false
	w.launch = func(_ context.Context, home, native string, r release, _ int, _ bool) (*process, error) {
		cfg, err := settings(home)
		if err != nil || (reject && cfg.Plugins.Enabled) {
			return nil, errors.New("test failure")
		}
		p := &process{done: make(chan struct{})}
		p.terminate = func() { close(p.done) }
		return p, nil
	}
	if err := w.operate("plugins-off", 0); err != nil || w.child.alive() {
		t.Fatal("must stay stopped", err)
	}
	if err := w.operate("start", 0); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(filepath.Join(w.home, "config.yaml"))
	reject = true
	if err := w.operate("plugins-on", 0); err == nil || !w.child.alive() {
		t.Fatal("previous service should have recovered")
	}
	after, _ := os.ReadFile(filepath.Join(w.home, "config.yaml"))
	if !bytes.Equal(original, after) || w.j.Current != current || *w.j.Previous != prev {
		t.Fatal("lost configuration or rollback")
	}
	reject = false
	if err := w.operate("plugins-on", 0); err != nil || !*w.status().PluginsOn || *w.j.Previous != prev {
		t.Fatal("retry failed", err)
	}
}
