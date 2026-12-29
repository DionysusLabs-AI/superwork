// Package plugindaemon runs code-first plugins as isolated worker processes
// inside one trusted container. It owns the package store, unpacking, process
// lifecycle, health checks and HTTP routing (/rt/<key>/...). The kernel only
// talks to this daemon; plugins never need their own container or port.
package plugindaemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Addr           string
	Token          string
	DataDir        string
	BundledDir     string
	DatabaseURL    string
	SDKURL         string
	SigningPubKeys []string
}

// Manifest is the static description stored in plugin.yaml inside a .swpkg.
type Manifest struct {
	Key         string   `yaml:"key" json:"key"`
	Version     string   `yaml:"version" json:"version"`
	Title       string   `yaml:"title" json:"title"`
	Description string   `yaml:"description" json:"description"`
	Entrypoint  string   `yaml:"entrypoint" json:"entrypoint"`
	UI          string   `yaml:"ui" json:"ui"`
	Permissions []string `yaml:"permissions" json:"permissions"`
}

type pkg struct {
	Manifest
	Source string // bundled | uploaded
	File   string
	Dir    string
}

type running struct {
	pkg       pkg
	Port      int
	Cmd       *exec.Cmd
	StartedAt time.Time
	done      chan struct{}
}

type InstallResult struct {
	Plugin          Manifest `json:"plugin"`
	Healthy         bool     `json:"healthy"`
	Upgraded        bool     `json:"upgraded"`
	PreviousVersion string   `json:"previous_version,omitempty"`
}

type PackageView struct {
	Key            string   `json:"key"`
	Version        string   `json:"version"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Permissions    []string `json:"permissions"`
	Source         string   `json:"source"`
	Versions       []string `json:"versions"`
	BundledVersion string   `json:"bundled_version,omitempty"`
	Installed      bool     `json:"installed"`
	RunningVersion string   `json:"running_version,omitempty"`
	Healthy        bool     `json:"healthy"`
}

type Daemon struct {
	cfg      Config
	opMu     sync.Mutex
	mu       sync.RWMutex
	packages map[string]map[string]*pkg
	running  map[string]*running
	state    map[string]string
	pubKeys  []ed25519.PublicKey
	hc       *http.Client
	proxyHC  *http.Client
}

var keyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)
var versionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,31}$`)

func New(cfg Config) (*Daemon, error) {
	if cfg.Token == "" {
		cfg.Token = "superwork-plugin-token"
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "/data"
	}
	if cfg.BundledDir == "" {
		cfg.BundledDir = "/app/bundled"
	}
	cfg.DataDir = strings.TrimRight(cfg.DataDir, "/")
	cfg.BundledDir = strings.TrimRight(cfg.BundledDir, "/")
	for _, d := range []string{cfg.DataDir + "/packages", cfg.DataDir + "/plugins", cfg.DataDir + "/tmp"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	d := &Daemon{
		cfg:      cfg,
		packages: map[string]map[string]*pkg{},
		running:  map[string]*running{},
		state:    map[string]string{},
		hc:       &http.Client{Timeout: 800 * time.Millisecond},
		proxyHC:  &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 10 * time.Minute, IdleConnTimeout: 90 * time.Second}},
	}
	for _, raw := range cfg.SigningPubKeys {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		b, derr := base64.StdEncoding.DecodeString(raw)
		if derr != nil || len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("PLUGIN_SIGNING_PUBKEY 非法（需 base64 编码的 32 字节 ed25519 公钥）")
		}
		d.pubKeys = append(d.pubKeys, ed25519.PublicKey(b))
	}
	if len(d.pubKeys) == 0 {
		return nil, fmt.Errorf("未配置插件签名公钥（PLUGIN_SIGNING_PUBKEY），拒绝加载未签名插件")
	}
	d.loadState()
	d.scanDir(cfg.BundledDir, "bundled")
	d.scanDir(filepath.Join(cfg.DataDir, "packages"), "uploaded")
	return d, nil
}

func (d *Daemon) scanDir(dir, source string) {
	if source == "bundled" {
		files, _ := filepath.Glob(filepath.Join(dir, "*.swpkg"))
		for _, f := range files {
			m, err := d.inspectPackageFile(f)
			if err != nil {
				log.Printf("[daemon] 跳过无法解析的安装包 %s: %v", f, err)
				continue
			}
			d.addPkg(&pkg{Manifest: *m, Source: source, File: f, Dir: d.pluginDir(m.Key, m.Version)}, true)
		}
		return
	}
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(path, ".swpkg") {
			return nil
		}
		m, perr := d.inspectPackageFile(path)
		if perr != nil {
			log.Printf("[daemon] 跳过无法解析的安装包 %s: %v", path, perr)
			return nil
		}
		d.addPkg(&pkg{Manifest: *m, Source: source, File: path, Dir: d.pluginDir(m.Key, m.Version)}, true)
		return nil
	})
}

func (d *Daemon) pluginDir(key, version string) string {
	return filepath.Join(d.cfg.DataDir, "plugins", key, version)
}

func (d *Daemon) addPkg(p *pkg, initial bool) {
	if initial {
		if d.packages[p.Key] == nil {
			d.packages[p.Key] = map[string]*pkg{}
		}
		if old := d.packages[p.Key][p.Version]; old == nil || p.Source == "uploaded" {
			d.packages[p.Key][p.Version] = p
		}
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.packages[p.Key] == nil {
		d.packages[p.Key] = map[string]*pkg{}
	}
	d.packages[p.Key][p.Version] = p
}

func (d *Daemon) stateFile() string { return filepath.Join(d.cfg.DataDir, "state.json") }

func (d *Daemon) loadState() {
	raw, err := os.ReadFile(d.stateFile())
	if err != nil {
		return
	}
	_ = json.Unmarshal(raw, &d.state)
}

func (d *Daemon) saveStateLocked() {
	raw, _ := json.MarshalIndent(d.state, "", "  ")
	tmp := d.stateFile() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, d.stateFile())
	}
}

// ---------- manifest / package helpers ----------

// ---------- signed package envelope ----------
// .swpkg = tar.gz containing signature.txt ("ed25519:<b64>") and payload.tar.gz.
// The signature covers the exact payload.tar.gz bytes.

type envelope struct {
	payload []byte
	sig     []byte
}

func parseEnvelope(data []byte) (*envelope, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("安装包不是有效的签名包（gzip 头错误）")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var payload []byte
	var sigRaw string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取安装包失败: %w", err)
		}
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(hdr.Name)), "./")
		switch name {
		case "payload.tar.gz":
			payload, err = io.ReadAll(io.LimitReader(tr, 500<<20))
			if err != nil {
				return nil, err
			}
		case "signature.txt":
			raw, rerr := io.ReadAll(io.LimitReader(tr, 4096))
			if rerr != nil {
				return nil, rerr
			}
			sigRaw = strings.TrimSpace(string(raw))
		}
	}
	if len(payload) == 0 || sigRaw == "" {
		return nil, fmt.Errorf("安装包缺少签名（signature.txt）或载荷（payload.tar.gz），仅接受经 swpack 签名的 .swpkg")
	}
	if !strings.HasPrefix(sigRaw, "ed25519:") {
		return nil, fmt.Errorf("不支持的安装包签名格式")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sigRaw, "ed25519:"))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("安装包签名内容非法")
	}
	return &envelope{payload: payload, sig: sig}, nil
}

func (d *Daemon) verifyEnvelope(env *envelope) error {
	for _, pk := range d.pubKeys {
		if ed25519.Verify(pk, env.payload, env.sig) {
			return nil
		}
	}
	return fmt.Errorf("安装包签名校验失败：未由受信任公钥签发")
}

func readPayloadManifest(payload []byte) (*Manifest, error) {
	gz, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("安装包载荷不是有效的 tar.gz")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取安装包载荷失败: %w", err)
		}
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(hdr.Name)), "./")
		if name == "plugin.yaml" {
			raw, rerr := io.ReadAll(io.LimitReader(tr, 1<<20))
			if rerr != nil {
				return nil, rerr
			}
			var m Manifest
			if uerr := yaml.Unmarshal(raw, &m); uerr != nil {
				return nil, fmt.Errorf("解析 plugin.yaml 失败: %w", uerr)
			}
			if err := validateManifest(&m); err != nil {
				return nil, err
			}
			return &m, nil
		}
	}
	return nil, fmt.Errorf("安装包缺少 plugin.yaml")
}

// inspectPackageBytes verifies the signature and returns the manifest.
func (d *Daemon) inspectPackageBytes(data []byte) (*Manifest, error) {
	env, err := parseEnvelope(data)
	if err != nil {
		return nil, err
	}
	if err := d.verifyEnvelope(env); err != nil {
		return nil, err
	}
	return readPayloadManifest(env.payload)
}

func (d *Daemon) inspectPackageFile(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return d.inspectPackageBytes(data)
}

func validateManifest(m *Manifest) error {
	m.Key = strings.TrimSpace(m.Key)
	m.Version = strings.TrimSpace(m.Version)
	m.Title = strings.TrimSpace(m.Title)
	m.Description = strings.TrimSpace(m.Description)
	m.Entrypoint = strings.TrimSpace(m.Entrypoint)
	m.UI = strings.TrimSpace(m.UI)
	if !keyRe.MatchString(m.Key) {
		return fmt.Errorf("plugin.yaml key 非法（仅小写字母、数字、- 与 _）")
	}
	if !versionRe.MatchString(m.Version) {
		return fmt.Errorf("plugin.yaml version 非法")
	}
	if m.Title == "" {
		m.Title = m.Key
	}
	if m.Entrypoint == "" {
		m.Entrypoint = "bin/plugin"
	}
	if strings.HasPrefix(m.Entrypoint, "/") || strings.Contains(m.Entrypoint, "..") {
		return fmt.Errorf("plugin.yaml entrypoint 非法")
	}
	if m.UI == "" {
		m.UI = "ui"
	}
	if strings.Contains(m.UI, "..") {
		return fmt.Errorf("plugin.yaml ui 路径非法")
	}
	if m.Permissions == nil {
		m.Permissions = []string{}
	}
	return nil
}

func extractVerifiedPackage(d *Daemon, file, dir string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	env, err := parseEnvelope(data)
	if err != nil {
		return err
	}
	if err := d.verifyEnvelope(env); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	gz, err := gzip.NewReader(bytes.NewReader(env.payload))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanBase := filepath.Clean(dir) + string(os.PathSeparator)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(hdr.Name)), "./")
		if name == "" || name == "." {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			return fmt.Errorf("安装包包含非法路径: %s", hdr.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanBase) {
			return fmt.Errorf("安装包包含非法路径: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if hdr.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, io.LimitReader(tr, 400<<20)); err != nil {
				_ = out.Close()
				return err
			}
			_ = out.Close()
		}
	}
	return os.WriteFile(filepath.Join(dir, ".ready"), []byte("ok"), 0o644)
}

func cmpVersion(a, b string) int {
	pa := strings.Split(strings.ReplaceAll(a, "-", "."), ".")
	pb := strings.Split(strings.ReplaceAll(b, "-", "."), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func (d *Daemon) findPkg(key, version string) *pkg {
	d.mu.RLock()
	defer d.mu.RUnlock()
	vs := d.packages[key]
	if len(vs) == 0 {
		return nil
	}
	if version != "" {
		if p := vs[version]; p != nil {
			cp := *p
			return &cp
		}
		return nil
	}
	var best *pkg
	for _, p := range vs {
		if best == nil || cmpVersion(p.Version, best.Version) > 0 {
			best = p
		}
	}
	if best == nil {
		return nil
	}
	cp := *best
	return &cp
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (d *Daemon) checkHealth(port int) bool {
	resp, err := d.hc.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/healthz")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	return resp.StatusCode == 200
}

// startProcess extracts and launches a plugin, waits for /healthz, and registers
// it in the running map. It must be called without holding d.mu.
func (d *Daemon) startProcess(rec *pkg) (*running, error) {
	if err := extractVerifiedPackage(d, rec.File, rec.Dir); err != nil {
		return nil, fmt.Errorf("解压安装包失败: %w", err)
	}
	entry := filepath.Join(rec.Dir, filepath.FromSlash(rec.Entrypoint))
	if err := os.Chmod(entry, 0o755); err != nil {
		return nil, fmt.Errorf("插件入口不存在或不可执行: %w", err)
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	uiDir := filepath.Join(rec.Dir, filepath.FromSlash(rec.UI))
	cmd := exec.Command(entry)
	cmd.Dir = rec.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/tmp", "TMPDIR=/tmp", "TZ=" + envOr("TZ", "Asia/Shanghai"),
		"PLUGIN_KEY=" + rec.Key,
		"PLUGIN_TITLE=" + rec.Title,
		"PLUGIN_DESC=" + rec.Description,
		"PLUGIN_VERSION=" + rec.Version,
		"PLUGIN_PORT=" + strconv.Itoa(port),
		"PLUGIN_HOST=127.0.0.1",
		"PLUGIN_TOKEN=" + d.cfg.Token,
		"PLUGIN_UI_DIR=" + uiDir,
		"DATABASE_URL=" + d.cfg.DatabaseURL,
		"KERNEL_SDK_URL=" + d.cfg.SDKURL,
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动插件进程失败: %w", err)
	}
	r := &running{pkg: *rec, Port: port, Cmd: cmd, StartedAt: time.Now(), done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(r.done)
		d.mu.Lock()
		if cur := d.running[rec.Key]; cur == r {
			delete(d.running, rec.Key)
		}
		d.mu.Unlock()
		log.Printf("[daemon] 插件 %s 进程已退出", rec.Key)
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		select {
		case <-r.done:
			return nil, fmt.Errorf("插件启动后立即退出（请查看 daemon 日志）")
		default:
		}
		if d.checkHealth(port) {
			// verify the running process really is the manifest key we expected
			if keyOK, err := d.verifyRuntimeKey(port, rec.Key); err == nil && keyOK {
				select {
				case <-r.done:
					return nil, fmt.Errorf("插件启动后退出")
				default:
				}
				d.mu.Lock()
				d.running[rec.Key] = r
				d.mu.Unlock()
				log.Printf("[daemon] 已启动插件 %s v%s（端口 %d）", rec.Key, rec.Version, port)
				return r, nil
			}
		}
		if time.Now().After(deadline) {
			d.terminate(r)
			return nil, fmt.Errorf("插件健康检查超时（20s）")
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (d *Daemon) verifyRuntimeKey(port int, key string) (bool, error) {
	resp, err := d.hc.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/manifest")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("manifest status %d", resp.StatusCode)
	}
	var m struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return false, err
	}
	return m.Key == key, nil
}

func (d *Daemon) terminate(r *running) {
	if r == nil || r.Cmd == nil || r.Cmd.Process == nil {
		return
	}
	pid := r.Cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-r.done:
		return
	case <-time.After(4 * time.Second):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
	}
}

func (d *Daemon) stopKey(key string) {
	d.mu.RLock()
	r := d.running[key]
	d.mu.RUnlock()
	if r == nil {
		return
	}
	d.terminate(r)
	d.mu.Lock()
	if d.running[key] == r {
		delete(d.running, key)
	}
	d.mu.Unlock()
}

// installVersion must be called with d.opMu held.
func (d *Daemon) installVersion(key, version string) (*InstallResult, error) {
	rec := d.findPkg(key, version)
	if rec == nil {
		return nil, fmt.Errorf("未找到插件安装包: %s %s", key, version)
	}
	d.mu.RLock()
	prev := d.running[key]
	d.mu.RUnlock()
	if prev != nil && prev.pkg.Version == rec.Version && d.checkHealth(prev.Port) {
		d.mu.Lock()
		d.state[key] = rec.Version
		d.saveStateLocked()
		d.mu.Unlock()
		return &InstallResult{Plugin: rec.Manifest, Healthy: true, Upgraded: false}, nil
	}
	var prevRec *pkg
	prevVersion := ""
	if prev != nil {
		cp := prev.pkg
		prevRec = &cp
		prevVersion = prev.pkg.Version
		d.stopKey(key)
	}
	if _, err := d.startProcess(rec); err != nil {
		// roll back to the previous working version if there was one
		if prevRec != nil {
			if _, rerr := d.startProcess(prevRec); rerr != nil {
				log.Printf("[daemon] 回滚插件 %s 到 v%s 失败: %v", key, prevRec.Version, rerr)
			} else {
				d.mu.Lock()
				d.state[key] = prevRec.Version
				d.saveStateLocked()
				d.mu.Unlock()
			}
		}
		return nil, err
	}
	d.mu.Lock()
	d.state[key] = rec.Version
	d.saveStateLocked()
	d.mu.Unlock()
	return &InstallResult{Plugin: rec.Manifest, Healthy: true, Upgraded: prevRec != nil && prevVersion != rec.Version, PreviousVersion: prevVersion}, nil
}

func (d *Daemon) installKey(key, version string) (*InstallResult, error) {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	return d.installVersion(key, version)
}

// InstallPackage validates an uploaded .swpkg, stores it and starts (or upgrades) the plugin.
func (d *Daemon) InstallPackage(filename string, data []byte) (*InstallResult, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("安装包为空")
	}
	m, err := d.inspectPackageBytes(data)
	if err != nil {
		return nil, err
	}
	d.opMu.Lock()
	defer d.opMu.Unlock()
	storePath := filepath.Join(d.cfg.DataDir, "packages", m.Key, m.Version+".swpkg")
	if err := os.MkdirAll(filepath.Dir(storePath), 0o755); err != nil {
		return nil, err
	}
	tmp := filepath.Join(d.cfg.DataDir, "tmp", fmt.Sprintf("upload-%s-%d.swpkg", m.Key, time.Now().UnixNano()))
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, storePath); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	d.addPkg(&pkg{Manifest: *m, Source: "uploaded", File: storePath, Dir: d.pluginDir(m.Key, m.Version)}, false)
	log.Printf("[daemon] 收到安装包 %s v%s（%s，%d bytes）", m.Key, m.Version, filename, len(data))
	res, ierr := d.installVersion(m.Key, m.Version)
	if ierr != nil {
		// Remove the failed upload so it cannot become the "latest" package later;
		// installVersion has already rolled the running process back to its previous version.
		_ = os.Remove(storePath)
		d.mu.Lock()
		if mp := d.packages[m.Key]; mp != nil {
			if cur := mp[m.Version]; cur != nil && cur.Source == "uploaded" && cur.File == storePath {
				delete(mp, m.Version)
			}
		}
		d.mu.Unlock()
		return nil, ierr
	}
	return res, nil
}

func (d *Daemon) uninstallKey(key string) error {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	d.stopKey(key)
	d.mu.Lock()
	delete(d.state, key)
	d.saveStateLocked()
	d.mu.Unlock()
	return nil
}

// Upgrade restarts the plugin with the newest available package version.
func (d *Daemon) Upgrade(key string) (*InstallResult, error) {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	return d.installVersion(key, "")
}

// ---------- views ----------

func (d *Daemon) listPackages() []PackageView {
	d.mu.RLock()
	type snap struct {
		key     string
		latest  pkg
		vs      []string
		bundled string
	}
	snaps := []snap{}
	for key, m := range d.packages {
		s := snap{key: key}
		for v, p := range m {
			s.vs = append(s.vs, v)
			if s.latest.Key == "" || cmpVersion(v, s.latest.Version) > 0 {
				s.latest = *p
			}
			if p.Source == "bundled" && (s.bundled == "" || cmpVersion(v, s.bundled) > 0) {
				s.bundled = v
			}
		}
		sort.Slice(s.vs, func(i, j int) bool { return cmpVersion(s.vs[i], s.vs[j]) > 0 })
		snaps = append(snaps, s)
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].key < snaps[j].key })
	type runSnap struct {
		version string
		port    int
	}
	runs := map[string]runSnap{}
	for key, r := range d.running {
		runs[key] = runSnap{version: r.pkg.Version, port: r.Port}
	}
	d.mu.RUnlock()
	out := make([]PackageView, 0, len(snaps))
	for _, s := range snaps {
		v := PackageView{
			Key: s.key, Version: s.latest.Version, Title: s.latest.Title, Description: s.latest.Description,
			Permissions: s.latest.Permissions, Source: s.latest.Source, Versions: s.vs, BundledVersion: s.bundled,
		}
		if r, ok := runs[s.key]; ok {
			v.Installed = true
			v.RunningVersion = r.version
			v.Healthy = d.checkHealth(r.port)
		}
		out = append(out, v)
	}
	return out
}

// restoreActive starts plugins remembered in state.json after daemon restart.
func (d *Daemon) restoreActive() {
	d.mu.RLock()
	state := map[string]string{}
	for k, v := range d.state {
		state[k] = v
	}
	d.mu.RUnlock()
	for key, ver := range state {
		if _, err := d.installKey(key, ver); err != nil {
			log.Printf("[daemon] 恢复插件 %s v%s 失败: %v", key, ver, err)
		}
	}
}

// StopAll terminates every plugin process (called on shutdown).
func (d *Daemon) StopAll() {
	d.opMu.Lock()
	defer d.opMu.Unlock()
	d.mu.RLock()
	keys := make([]string, 0, len(d.running))
	for k := range d.running {
		keys = append(keys, k)
	}
	d.mu.RUnlock()
	for _, k := range keys {
		d.stopKey(k)
	}
}

// ---------- HTTP ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func (d *Daemon) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Daemon-Token")
		if subtle.ConstantTimeCompare([]byte(tok), []byte(d.cfg.Token)) != 1 {
			writeErr(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "daemon token invalid")
			return
		}
		next(w, r)
	}
}

func (d *Daemon) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		d.mu.RLock()
		n := len(d.running)
		d.mu.RUnlock()
		writeJSON(w, 200, map[string]any{"ok": true, "running": n})
	})
	mux.HandleFunc("GET /packages", d.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"items": d.listPackages()})
	}))
	mux.HandleFunc("POST /install", d.auth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key     string `json:"key"`
			Version string `json:"version"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
			writeErr(w, 400, "E_VALIDATION", "请求体解析失败")
			return
		}
		if strings.TrimSpace(in.Key) == "" {
			writeErr(w, 400, "E_VALIDATION", "缺少插件 key")
			return
		}
		res, err := d.installKey(strings.TrimSpace(in.Key), strings.TrimSpace(in.Version))
		if err != nil {
			writeErr(w, 500, "E_PLUGIN_INSTALL", err.Error())
			return
		}
		writeJSON(w, 200, res)
	}))
	mux.HandleFunc("POST /install-package", d.auth(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 300<<20))
		if err != nil {
			writeErr(w, 400, "E_VALIDATION", "读取安装包失败")
			return
		}
		res, err := d.InstallPackage(r.Header.Get("X-Package-Name"), data)
		if err != nil {
			writeErr(w, 400, "E_PLUGIN_INSTALL", err.Error())
			return
		}
		writeJSON(w, 200, res)
	}))
	mux.HandleFunc("POST /uninstall/{key}", d.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := d.uninstallKey(r.PathValue("key")); err != nil {
			writeErr(w, 500, "E_PLUGIN_UNINSTALL", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "key": r.PathValue("key")})
	}))
	mux.HandleFunc("POST /upgrade/{key}", d.auth(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		res, err := d.Upgrade(key)
		if err != nil {
			writeErr(w, 500, "E_PLUGIN_UPGRADE", err.Error())
			return
		}
		writeJSON(w, 200, res)
	}))
	mux.HandleFunc("/rt/{key}/api/{rest...}", d.auth(func(w http.ResponseWriter, r *http.Request) {
		d.proxy(w, r, "api")
	}))
	mux.HandleFunc("/rt/{key}/ui/{rest...}", d.auth(func(w http.ResponseWriter, r *http.Request) {
		d.proxy(w, r, "ui")
	}))
	return mux
}

func (d *Daemon) proxy(w http.ResponseWriter, r *http.Request, kind string) {
	key := r.PathValue("key")
	rest := r.PathValue("rest")
	d.mu.RLock()
	run := d.running[key]
	d.mu.RUnlock()
	if run == nil {
		writeErr(w, http.StatusServiceUnavailable, "E_PLUGIN_UNAVAILABLE", "插件未运行或正在启动")
		return
	}
	path := "/" + kind + "/" + strings.TrimLeft(rest, "/")
	if kind == "ui" && (rest == "" || strings.HasSuffix(path, "/")) {
		path += "index.html"
	}
	target := "http://127.0.0.1:" + strconv.Itoa(run.Port) + path
	if q := r.URL.RawQuery; q != "" {
		target += "?" + q
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if err != nil {
		writeErr(w, 500, "E_INTERNAL", err.Error())
		return
	}
	req.ContentLength = r.ContentLength
	for k, vals := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" || lk == "connection" || lk == "x-daemon-token" || strings.HasPrefix(lk, "accept-encoding") {
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := d.proxyHC.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "E_PLUGIN_UNAVAILABLE", "插件调用失败: "+err.Error())
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		if lk == "connection" || lk == "transfer-encoding" || lk == "content-length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// Run starts the HTTP server and blocks until SIGINT/SIGTERM.
func (d *Daemon) Run() error {
	srv := &http.Server{Addr: d.cfg.Addr, Handler: d.Handler(), ReadHeaderTimeout: 15 * time.Second}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("[daemon] plugin-daemon listening on %s, data=%s, bundled=%s", d.cfg.Addr, d.cfg.DataDir, d.cfg.BundledDir)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	go d.restoreActive()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-sigCh:
		log.Printf("[daemon] shutting down...")
		d.StopAll()
		_ = srv.Close()
		return nil
	}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// Env returns a trimmed environment value.
func Env(key string) string { return strings.TrimSpace(os.Getenv(key)) }
