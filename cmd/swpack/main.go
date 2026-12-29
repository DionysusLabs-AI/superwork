// swpack builds and verifies signed SuperWork plugin packages (.swpkg).
//
// Package format (tar.gz):
//
//	signature.txt   "ed25519:<base64 signature over payload.tar.gz bytes>"
//	payload.tar.gz  tar.gz containing plugin.yaml, bin/plugin, ui/...
//
// Usage:
//
//	swpack keygen
//	swpack pack   --dir <plugin-dir> --key <base64-seed> --out <file.swpkg>
//	swpack verify --pub <base64-pubkey> --pkg <file.swpkg>
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "keygen":
		cmdKeygen()
	case "pack":
		cmdPack(os.Args[2:])
	case "verify":
		cmdVerify(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: swpack keygen | pack --dir DIR --key BASE64_SEED --out FILE | verify --pub BASE64_PUB --pkg FILE")
}

func cmdKeygen() {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		fatal(err)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	fmt.Printf("PLUGIN_SIGNING_KEY=%s\nPLUGIN_SIGNING_PUBKEY=%s\n", base64.StdEncoding.EncodeToString(seed), base64.StdEncoding.EncodeToString(pub))
}

func cmdPack(args []string) {
	fs := flag.NewFlagSet("pack", flag.ExitOnError)
	dir := fs.String("dir", "", "plugin directory containing plugin.yaml, bin/ and ui/")
	keyB64 := fs.String("key", "", "base64 ed25519 seed (PLUGIN_SIGNING_KEY)")
	out := fs.String("out", "", "output .swpkg path")
	_ = fs.Parse(args)
	if *dir == "" || *keyB64 == "" || *out == "" {
		usage()
		os.Exit(2)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*keyB64))
	if err != nil || len(seed) != ed25519.SeedSize {
		fatal(fmt.Errorf("PLUGIN_SIGNING_KEY 非法（需 32 字节 base64 seed）"))
	}
	priv := ed25519.NewKeyFromSeed(seed)
	payload, err := buildPayloadTarGz(*dir)
	if err != nil {
		fatal(err)
	}
	sig := ed25519.Sign(priv, payload)
	if err := writeEnvelope(*out, payload, sig); err != nil {
		fatal(err)
	}
	info, _ := os.Stat(*out)
	fmt.Printf("packed %s (%d bytes, payload %d bytes, sha256 of payload signed)\n", *out, info.Size(), len(payload))
}

func cmdVerify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	pubB64 := fs.String("pub", "", "base64 ed25519 public key (PLUGIN_SIGNING_PUBKEY)")
	pkg := fs.String("pkg", "", "package file")
	_ = fs.Parse(args)
	if *pubB64 == "" || *pkg == "" {
		usage()
		os.Exit(2)
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		fatal(fmt.Errorf("PLUGIN_SIGNING_PUBKEY 非法"))
	}
	data, err := os.ReadFile(*pkg)
	if err != nil {
		fatal(err)
	}
	payload, sig, err := parseEnvelope(data)
	if err != nil {
		fatal(err)
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), payload, sig) {
		fatal(fmt.Errorf("签名校验失败"))
	}
	m, err := readPayloadManifest(payload)
	if err != nil {
		fatal(err)
	}
	out, _ := json.MarshalIndent(m, "", "  ")
	fmt.Printf("signature ok\n%s\n", out)
}

func buildPayloadTarGz(dir string) ([]byte, error) {
	dir = filepath.Clean(dir)
	paths := []string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == dir || info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if strings.HasPrefix(rel, "..") {
			return fmt.Errorf("非法路径: %s", rel)
		}
		paths = append(paths, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, rel := range paths {
		abs := filepath.Join(dir, rel)
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		hdr := &tar.Header{
			Name:     filepath.ToSlash(rel),
			Mode:     int64(info.Mode().Perm()),
			Size:     info.Size(),
			ModTime:  info.ModTime(),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		f, err := os.Open(abs)
		if err != nil {
			return nil, err
		}
		_, cerr := io.Copy(tw, f)
		_ = f.Close()
		if cerr != nil {
			return nil, cerr
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeEnvelope(out string, payload, sig []byte) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	tmp := out + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	entries := []struct {
		name string
		data []byte
	}{
		{"signature.txt", []byte("ed25519:" + base64.StdEncoding.EncodeToString(sig) + "\n")},
		{"payload.tar.gz", payload},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.data)), Typeflag: tar.TypeReg}); err != nil {
			_ = f.Close()
			return err
		}
		if _, err := tw.Write(e.data); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, out)
}

func parseEnvelope(data []byte) ([]byte, []byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, nil, fmt.Errorf("安装包不是有效的签名包（gzip 头错误）")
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
			return nil, nil, fmt.Errorf("读取安装包失败: %w", err)
		}
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(hdr.Name)), "./")
		switch name {
		case "payload.tar.gz":
			payload, err = io.ReadAll(io.LimitReader(tr, 500<<20))
			if err != nil {
				return nil, nil, err
			}
		case "signature.txt":
			raw, err := io.ReadAll(io.LimitReader(tr, 4096))
			if err != nil {
				return nil, nil, err
			}
			sigRaw = strings.TrimSpace(string(raw))
		}
	}
	if len(payload) == 0 || sigRaw == "" {
		return nil, nil, fmt.Errorf("安装包缺少 payload.tar.gz 或 signature.txt，请使用已签名的 .swpkg 安装包")
	}
	if !strings.HasPrefix(sigRaw, "ed25519:") {
		return nil, nil, fmt.Errorf("不支持的签名格式")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sigRaw, "ed25519:"))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, nil, fmt.Errorf("签名内容非法")
	}
	return payload, sig, nil
}

type manifest struct {
	Key         string   `yaml:"key" json:"key"`
	Version     string   `yaml:"version" json:"version"`
	Title       string   `yaml:"title" json:"title"`
	Description string   `yaml:"description" json:"description"`
	Entrypoint  string   `yaml:"entrypoint" json:"entrypoint"`
	UI          string   `yaml:"ui" json:"ui"`
	Permissions []string `yaml:"permissions" json:"permissions"`
}

func readPayloadManifest(payload []byte) (*manifest, error) {
	gz, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("payload 不是有效的 tar.gz")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(hdr.Name)), "./")
		if name == "plugin.yaml" {
			raw, _ := io.ReadAll(io.LimitReader(tr, 1<<20))
			var m manifest
			if err := yaml.Unmarshal(raw, &m); err != nil {
				return nil, fmt.Errorf("解析 plugin.yaml 失败: %w", err)
			}
			return &m, nil
		}
	}
	return nil, fmt.Errorf("安装包缺少 plugin.yaml")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "swpack:", err)
	os.Exit(1)
}
