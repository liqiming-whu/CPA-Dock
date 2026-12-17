package main

import (
	"bytes"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type preferences struct {
	Server struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
		TLS  struct {
			Enable bool `yaml:"enable"`
		} `yaml:"tls"`
	} `yaml:"server"`
	Access struct {
		APIKeys []string `yaml:"api-keys"`
	} `yaml:"access"`
	Management struct {
		Key     string `yaml:"secret-key"`
		Disable bool   `yaml:"disable-control-panel"`
	} `yaml:"management"`
	Plugins struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"plugins"`
}

func validatePort(port int) error {
	if port < 1024 || port > 65535 {
		return errors.New("端口应在 1024 到 65535 之间")
	}
	return nil
}
func address(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }
func portFree(port int) error {
	if err := validatePort(port); err != nil {
		return err
	}
	l, err := net.Listen("tcp4", address(port))
	if err != nil {
		return fmt.Errorf("端口 %d 被占用或不可用。请换一个端口，其他服务不会被停止", port)
	}
	return l.Close()
}
func initConfig(home string, port int) error {
	cfg := filepath.Join(home, "config.yaml")
	if _, err := os.Stat(cfg); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if port == 0 {
		port = defaultPort
		for i := 0; i < 32; i++ {
			if portFree(port) == nil {
				break
			}
			port++
		}
	}
	if err := validatePort(port); err != nil {
		return err
	}
	key, e := secret()
	if e != nil {
		return e
	}
	api, e := secret()
	if e != nil {
		return e
	}
	// The official panel hashes this field on first run. Keep the initial login
	// password private, never embedded in the dashboard or passed on a URL.
	if err := atomicWrite(filepath.Join(home, "initial.key"), []byte(key), 0600); err != nil {
		return err
	}
	body := fmt.Sprintf(`config-version: 8
server:
  host: "127.0.0.1"
  port: %d
management:
  allow-remote: false
  secret-key: "%s"
  disable-control-panel: false
  disable-auto-update-panel: true
access:
  api-keys:
    - "sk-dock-%s"
oauth:
  auth-dir: "./oauth"
plugins:
  enabled: %t
  dir: "./plugins"
`, port, key, api, emptyPlugins(home))
	return atomicWrite(cfg, []byte(body), 0600)
}

// Only adopt the old, uncustomized 0.1 default in an empty local directory.
// Native libraries must never start just because the user replaced the launcher.
func emptyPlugins(home string) bool {
	dir := filepath.Join(home, "plugins")
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	files, err := os.ReadDir(dir)
	return err == nil && len(files) == 0
}
func migratePlugins(home string, raw []byte) ([]byte, error) {
	if !emptyPlugins(home) || len(raw) > 8<<20 {
		return raw, nil
	}
	var doc struct {
		Plugins yaml.Node `yaml:"plugins"`
	}
	if yaml.Unmarshal(raw, &doc) != nil || len(doc.Plugins.Content) != 4 {
		return raw, nil
	}
	section := doc.Plugins.Content
	if section[0].Value != "enabled" || section[1].Value != "false" || section[1].Tag != "!!bool" ||
		section[2].Value != "dir" || section[3].Value != "./plugins" || section[1].LineComment != "" {
		return raw, nil
	}
	changed, err := pluginConfig(raw, true)
	if err != nil {
		return raw, nil // Leave non-standard layouts to the upstream editor.
	}
	return changed, nil
}

// Edit the global flag, not any identically named per-plugin options. Avoid
// re-serializing OAuth, comments, plugin data or unrelated future YAML fields.
func pluginConfig(raw []byte, enabled bool) ([]byte, error) {
	bad := errors.New("无法安全修改 plugins.enabled，请用管理面板的配置编辑器修改")
	var doc struct {
		Plugins yaml.Node `yaml:"plugins"`
	}
	if len(raw) > 8<<20 || yaml.Unmarshal(raw, &doc) != nil {
		return nil, bad
	}
	value := strconv.FormatBool(enabled)
	section := doc.Plugins
	changed := raw
	switch {
	case section.Kind == 0:
		changed = append(bytes.Clone(raw), "\nplugins:\n  enabled: "+value+"\n"...)
	case section.Kind == yaml.MappingNode && section.Anchor == "" && section.Style&yaml.FlowStyle == 0:
		lines := strings.Split(string(raw), "\n")
		idx := -1
		for i := 0; i+1 < len(section.Content); i += 2 {
			k, v := section.Content[i], section.Content[i+1]
			if k.Value == "enabled" {
				if v.Tag != "!!bool" || v.Anchor != "" || k.Line != v.Line || v.Style != 0 {
					return nil, bad
				}
				idx = k.Line - 1
				break
			}
		}
		if idx < 0 {
			if len(section.Content) == 0 {
				return nil, bad
			}
			first := section.Content[0]
			if first.Line < 1 || first.Line > len(lines) || first.Column < 1 {
				return nil, bad
			}
			lines[first.Line-1] = strings.Repeat(" ", first.Column-1) + "enabled: " + value + "\n" + lines[first.Line-1]
		} else {
			if idx >= len(lines) {
				return nil, bad
			}
			left, right, ok := strings.Cut(lines[idx], ":")
			if !ok || strings.TrimSpace(left) != "enabled" {
				return nil, bad
			}
			body, _, _ := strings.Cut(right, "#")
			lines[idx] = left + ":" + strings.Replace(right, strings.TrimSpace(body), value, 1)
		}
		changed = []byte(strings.Join(lines, "\n"))
	default:
		return nil, bad
	}
	var check preferences
	if yaml.Unmarshal(changed, &check) != nil || check.Plugins.Enabled != enabled {
		return nil, bad
	}
	return changed, nil
}
func settings(home string) (preferences, error) {
	p := preferences{}
	b, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		return p, err
	}
	if len(b) > 8<<20 || yaml.Unmarshal(b, &p) != nil {
		return p, errors.New("无法解析 config.yaml，请检查 YAML 格式")
	}
	if p.Server.Host != "127.0.0.1" && p.Server.Host != "localhost" {
		return p, errors.New("此版本仅托管本机地址，请把 server.host 恢复为 127.0.0.1")
	}
	if p.Server.TLS.Enable {
		return p, errors.New("内核启用了 HTTPS，当前本地控制台仅支持回环 HTTP")
	}
	return p, validatePort(p.Server.Port)
}
func changePort(home string, port int) error {
	if err := portFree(port); err != nil {
		return err
	}
	cfg := filepath.Join(home, "config.yaml")
	raw, err := os.ReadFile(cfg)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil || len(doc.Content) != 1 {
		return errors.New("无效配置")
	}
	node := doc.Content[0]
	for _, part := range []string{"server", "port"} {
		var next *yaml.Node
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == part {
				next = node.Content[i+1]
				break
			}
		}
		if next == nil {
			return errors.New("找不到 server.port")
		}
		node = next
	}
	if node.Kind != yaml.ScalarNode {
		return errors.New("原端口格式有误")
	}
	// Change just the scalar in place for the v8 block style used by CPA.
	lines := strings.Split(string(raw), "\n")
	idx := node.Line - 1
	if idx < 0 || idx >= len(lines) {
		return errors.New("端口位置不可用")
	}
	left, right, ok := strings.Cut(lines[idx], ":")
	if !ok || strings.TrimSpace(left) != "port" {
		return errors.New("请在配置文件内修改非标准的端口行")
	}
	_, comment, hasComment := strings.Cut(right, "#")
	lines[idx] = left + ": " + strconv.Itoa(port)
	if hasComment {
		lines[idx] += " #" + comment
	}
	updated := []byte(strings.Join(lines, "\n"))
	var p preferences
	if yaml.Unmarshal(updated, &p) != nil || p.Server.Port != port {
		return errors.New("未能验证端口配置")
	}
	if err = atomicWrite(cfg+".previous", raw, 0600); err != nil {
		return err
	}
	return atomicWrite(cfg, updated, 0600)
}
