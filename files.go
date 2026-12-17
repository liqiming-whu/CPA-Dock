package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

const version = "0.2.0"
const defaultPort = 18317
const maxArchive = 180 << 20
const maxBinary = 380 << 20
const maxPanel = 32 << 20

//go:embed web/index.html web/app.js web/app.css web/mark.svg
var frontend embed.FS
var bundle fs.FS // Populated by release builds only. Tests use an in-memory fixture.

type part struct {
	Version string `json:"version"`
	Hash    string `json:"sha256"`
}
type release struct {
	Core  part `json:"core"`
	Panel part `json:"panel"`
}
type journal struct {
	DockVersion string   `json:"dockVersion,omitempty"`
	Current     release  `json:"current"`
	Previous    *release `json:"previous,omitempty"`
	Commit      string   `json:"commit,omitempty"`
}
type asset struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	Hash    string `json:"sha256"`
	Size    int64  `json:"size"`
}
type manifest struct {
	Core  asset `json:"core"`
	Panel asset `json:"panel"`
}

var hexHash = regexp.MustCompile("^[a-fA-F0-9]{64}$")
var semver = regexp.MustCompile(`^v?([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})$`)

func compare(a, b string) int {
	x, y := semver.FindStringSubmatch(a), semver.FindStringSubmatch(b)
	if len(x) != 4 || len(y) != 4 {
		return 0
	}
	for i := 1; i <= 3; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m > n {
			return 1
		}
		if m < n {
			return -1
		}
	}
	return 0
}
func validPair(r release) bool {
	for _, p := range []part{r.Core, r.Panel} {
		if !semver.MatchString(p.Version) || !hexHash.MatchString(p.Hash) {
			return false
		}
	}
	return true
}
func secret() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func digest(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func verifyFile(filename, expect string) error {
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expect {
		return errors.New("本地组件已改变，请恢复内置版本")
	}
	return nil
}
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if len(b) == 0 || int64(len(b)) > limit {
		return nil, errors.New("文件为空或超过大小限制")
	}
	return b, nil
}

// Write alongside the destination so a failed download never truncates an active file.
func atomicWrite(name string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}
func saveJSON(name string, obj any) error {
	b, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(name, append(b, '\n'), 0600)
}
func target(osname, arch string) (string, error) {
	if osname == "android" && arch == "arm64" {
		osname = "linux"
	}
	if osname != "windows" && osname != "darwin" && osname != "linux" {
		return "", fmt.Errorf("不支持的平台 %s", osname)
	}
	switch arch {
	case "arm64":
		arch = "aarch64"
	case "amd64":
	default:
		return "", errors.New("仅支持 x64 和 ARM64")
	}
	ext := ".tar.gz"
	if osname == "windows" {
		ext = ".zip"
	}
	return osname + "_" + arch + ext, nil
}
func filename(kind, ver string) string {
	if kind == "panel" {
		return "management.html"
	}
	suffix, err := target(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return ""
	}
	return "CLIProxyAPI_" + strings.TrimPrefix(ver, "v") + "_" + suffix
}
func binaryName() string {
	if runtime.GOOS == "windows" {
		return "cli-proxy-api.exe"
	}
	return "cli-proxy-api"
}
func checkBinary(data []byte, system, arch string) error {
	r := bytes.NewReader(data)
	switch system {
	case "windows":
		p, err := pe.NewFile(r)
		if err != nil {
			return err
		}
		if (arch == "arm64" && p.Machine == pe.IMAGE_FILE_MACHINE_ARM64) || (arch == "amd64" && p.Machine == pe.IMAGE_FILE_MACHINE_AMD64) {
			return nil
		}
	case "darwin":
		p, err := macho.NewFile(r)
		if err != nil {
			return err
		}
		if (arch == "arm64" && p.Cpu == macho.CpuArm64) || (arch == "amd64" && p.Cpu == macho.CpuAmd64) {
			return nil
		}
	case "android", "linux":
		p, err := elf.NewFile(r)
		if err != nil {
			return err
		}
		if (arch == "arm64" && p.Machine == elf.EM_AARCH64) || (arch == "amd64" && p.Machine == elf.EM_X86_64) {
			return nil
		}
	}
	return errors.New("内核与设备架构不匹配")
}
func unpack(payload []byte, name string, zipMode bool) ([]byte, error) {
	if zipMode {
		reader, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
		if err != nil {
			return nil, err
		}
		for _, entry := range reader.File {
			if entry.Name != name || !entry.Mode().IsRegular() {
				continue
			}
			f, err := entry.Open()
			if err != nil {
				return nil, err
			}
			defer f.Close()
			return readBounded(f, maxBinary)
		}
	} else {
		stream, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		reader := tar.NewReader(io.LimitReader(stream, maxBinary+16<<20))
		for {
			header, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if header.Typeflag == tar.TypeReg && (header.Name == name || header.Name == "./"+name) {
				return readBounded(reader, maxBinary)
			}
		}
	}
	return nil, errors.New("发布包中没有匹配的内核")
}
func partPath(kind string, p part) string {
	if !hexHash.MatchString(p.Hash) {
		panic("invalid object key")
	}
	name := binaryName()
	if kind == "panel" {
		name = "management.html"
	}
	return filepath.Join("objects", p.Hash, name)
}
func stage(home, kind string, pack asset, b []byte) (part, error) {
	invalid := errors.New("发布包名称、版本、大小或 SHA-256 校验失败")
	if kind != "core" && kind != "panel" || !semver.MatchString(pack.Version) || pack.Name != filename(kind, pack.Version) || int64(len(b)) != pack.Size || digest(b) != pack.Hash {
		return part{}, invalid
	}
	mode := os.FileMode(0600)
	if kind == "core" {
		if len(b) > maxArchive {
			return part{}, invalid
		}
		bin, err := unpack(b, binaryName(), runtime.GOOS == "windows")
		if err != nil {
			return part{}, err
		}
		if err = checkBinary(bin, runtime.GOOS, runtime.GOARCH); err != nil {
			return part{}, fmt.Errorf("无效的内核文件: %w", err)
		}
		b = bin
		mode = 0700
	} else if len(b) > maxPanel || !bytes.Contains(bytes.ToLower(b[:min(1200, len(b))]), []byte("<html")) || !bytes.Contains(b, []byte("<script")) {
		return part{}, errors.New("管理面板内容不完整")
	}
	p := part{pack.Version, digest(b)}
	dest := filepath.Join(home, partPath(kind, p))
	if verifyFile(dest, p.Hash) != nil {
		if err := atomicWrite(dest, b, mode); err != nil {
			return part{}, err
		}
	}
	return p, verifyFile(dest, p.Hash)
}
func loadBundle(home string) (release, error) {
	var r release
	var m manifest
	if bundle == nil {
		return r, errors.New("未包含内置组件，请使用打包脚本构建")
	}
	raw, err := fs.ReadFile(bundle, "manifest.json")
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(raw, &m); err != nil {
		return r, err
	}
	for _, v := range []struct {
		kind string
		info asset
		out  *part
	}{{"core", m.Core, &r.Core}, {"panel", m.Panel, &r.Panel}} {
		data, e := fs.ReadFile(bundle, v.kind+".bin")
		if e != nil {
			return r, e
		}
		*v.out, e = stage(home, v.kind, v.info, data)
		if e != nil {
			return r, e
		}
	}
	return r, nil
}
