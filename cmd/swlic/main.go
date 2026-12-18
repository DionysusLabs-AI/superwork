package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"superwork/internal/license"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: swlic gen-keypair | issue -priv <b64> -licensee <name> [-features a,b] [-days 365] [-limits json] | verify -pub <b64> -license <lic>")
		os.Exit(1)
	}
	switch os.Args[1] {
	case "gen-keypair":
		pub, priv, err := license.GenerateKeyPair()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("SUPERWORK_LICENSE_PUBKEY=%s\n", base64.StdEncoding.EncodeToString(pub))
		fmt.Printf("SUPERWORK_LICENSE_PRIVKEY=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()))
	case "issue":
		fs := flag.NewFlagSet("issue", flag.ExitOnError)
		priv := fs.String("priv", os.Getenv("SUPERWORK_LICENSE_PRIVKEY"), "base64 ed25519 seed (32 bytes)")
		licensee := fs.String("licensee", "Demo Customer", "licensee")
		features := fs.String("features", "core,audit,workflow,agent,knowledge", "comma separated features")
		days := fs.Int("days", 365, "valid days")
		limits := fs.String("limits", `{"tenants":1,"seats":50,"runs_per_month":100000,"token_per_month":50000000}`, "limits json")
		_ = fs.Parse(os.Args[2:])
		seed, err := base64.StdEncoding.DecodeString(*priv)
		if err != nil || len(seed) != ed25519.SeedSize {
			fmt.Fprintln(os.Stderr, "invalid -priv seed (need base64 32-byte seed)")
			os.Exit(1)
		}
		key := ed25519.NewKeyFromSeed(seed)
		var lim map[string]any
		if err := json.Unmarshal([]byte(*limits), &lim); err != nil {
			fmt.Fprintln(os.Stderr, "invalid limits json:", err)
			os.Exit(1)
		}
		now := time.Now()
		p := license.Payload{
			V: 1, Licensee: *licensee, KeyID: fmt.Sprintf("k-%d", now.Year()),
			Features: strings.Split(*features, ","), Limits: lim,
			IssuedAt: now.Unix(), ExpiresAt: now.AddDate(0, 0, *days).Unix(),
		}
		lic, err := license.Sign(key, p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(lic)
	case "verify":
		fs := flag.NewFlagSet("verify", flag.ExitOnError)
		pubB64 := fs.String("pub", os.Getenv("SUPERWORK_LICENSE_PUBKEY"), "base64 public key")
		lic := fs.String("license", "", "license string")
		_ = fs.Parse(os.Args[2:])
		pub, err := base64.StdEncoding.DecodeString(*pubB64)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			fmt.Fprintln(os.Stderr, "invalid -pub")
			os.Exit(1)
		}
		p, err := license.Verify(ed25519.PublicKey(pub), *lic)
		if err != nil {
			fmt.Fprintln(os.Stderr, "INVALID:", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(p, "", "  ")
		fmt.Println(string(out))
	default:
		fmt.Fprintln(os.Stderr, "unknown subcommand")
		os.Exit(1)
	}
}
