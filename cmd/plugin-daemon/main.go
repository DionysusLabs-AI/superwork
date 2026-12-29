package main

import (
	"log"
	"os"
	"strings"

	"superwork/internal/plugindaemon"
)

func main() {
	cfg := plugindaemon.Config{
		Addr:           ":" + envOr("PLUGIN_DAEMON_PORT", "8300"),
		Token:          envOr("PLUGIN_TOKEN", "superwork-plugin-token"),
		DataDir:        envOr("PLUGIN_DATA_DIR", "/data"),
		BundledDir:     envOr("PLUGIN_BUNDLED_DIR", "/app/bundled"),
		DatabaseURL:    envOr("DATABASE_URL", "postgres://superwork:superwork@postgres:5432/superwork?sslmode=disable"),
		SDKURL:         envOr("KERNEL_SDK_URL", "http://superwork:8080/api/v1/plugin-sdk"),
		SigningPubKeys: splitEnv("PLUGIN_SIGNING_PUBKEY"),
	}
	d, err := plugindaemon.New(cfg)
	if err != nil {
		log.Fatalf("init plugin-daemon: %v", err)
	}
	if err := d.Run(); err != nil {
		log.Fatalf("plugin-daemon: %v", err)
	}
}

func envOr(key, def string) string {
	if v := plugindaemon.Env(key); v != "" {
		return v
	}
	return def
}

func splitEnv(key string) []string {
	out := []string{}
	for _, p := range strings.Split(os.Getenv(key), ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}
