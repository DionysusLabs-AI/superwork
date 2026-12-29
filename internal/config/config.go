package config

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is loaded from environment (12-factor); optional YAML is intentionally
// avoided in v1 so the single-binary deploy stays trivially auditable.
type Config struct {
	Addr                  string
	InternalAddr          string
	DatabaseURL           string
	ValkeyAddr            string
	ValkeyPassword        string
	S3Endpoint            string
	S3AccessKey           string
	S3SecretKey           string
	S3Bucket              string
	S3UseSSL              bool
	DocEngineURL          string
	JWTSecret             string
	MasterKey             []byte // 32 bytes, AES-256-GCM
	PublicURL             string
	AdminEmail            string
	AdminPassword         string
	AdminTenant           string
	RequireLicense        bool
	AppPublishApproval    bool
	HTTPAllowlist         []string
	WorkerConcurrency     int
	JobPollInterval       time.Duration
	ApprovalTTL           time.Duration
	InstanceID            string
	DevMode               bool
	DataDir               string
	PluginToken           string
	PluginDaemonURL       string
	EnableBash            bool
	ApprovalEscalateAfter time.Duration
	SandboxURL            string
	SandboxToken          string
	// SMTP（内网邮件服务）：配置后支持员工邮箱验证码自助重置密码；未配置时回退管理员审批
	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string
	SMTPTLS  string // none | starttls | tls
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func Load() (*Config, error) {
	c := &Config{
		Addr:                  env("SUPERWORK_ADDR", ":8080"),
		InternalAddr:          env("SUPERWORK_INTERNAL_ADDR", ":9090"),
		DatabaseURL:           env("DATABASE_URL", "postgres://superwork:superwork@127.0.0.1:5432/superwork?sslmode=disable"),
		ValkeyAddr:            env("VALKEY_ADDR", "127.0.0.1:6379"),
		ValkeyPassword:        env("VALKEY_PASSWORD", ""),
		S3Endpoint:            env("S3_ENDPOINT", "127.0.0.1:9000"),
		S3AccessKey:           env("S3_ACCESS_KEY", "superwork"),
		S3SecretKey:           env("S3_SECRET_KEY", "superwork-secret"),
		S3Bucket:              env("S3_BUCKET", "superwork"),
		S3UseSSL:              envBool("S3_USE_SSL", false),
		DocEngineURL:          strings.TrimRight(env("DOCENGINE_URL", "http://127.0.0.1:8000"), "/"),
		JWTSecret:             env("JWT_SECRET", ""),
		PublicURL:             strings.TrimRight(env("SUPERWORK_PUBLIC_URL", "http://127.0.0.1:8080"), "/"),
		AdminEmail:            env("SUPERWORK_ADMIN_EMAIL", "admin@superwork.local"),
		AdminPassword:         env("SUPERWORK_ADMIN_PASSWORD", "Admin@12345"),
		AdminTenant:           env("SUPERWORK_ADMIN_TENANT", "默认工作空间"),
		RequireLicense:        envBool("SUPERWORK_REQUIRE_LICENSE", false),
		AppPublishApproval:    envBool("SUPERWORK_APP_PUBLISH_APPROVAL", true),
		WorkerConcurrency:     envInt("SUPERWORK_WORKERS", 4),
		JobPollInterval:       time.Duration(envInt("SUPERWORK_JOB_POLL_MS", 300)) * time.Millisecond,
		ApprovalTTL:           time.Duration(envInt("SUPERWORK_APPROVAL_TTL_HOURS", 24)) * time.Hour,
		InstanceID:            env("SUPERWORK_INSTANCE_ID", "superwork-1"),
		DevMode:               envBool("SUPERWORK_DEV_MODE", false),
		DataDir:               env("SUPERWORK_DATA_DIR", "/data"),
		PluginToken:           env("SUPERWORK_PLUGIN_TOKEN", "superwork-plugin-token"),
		PluginDaemonURL:       env("PLUGIN_DAEMON_URL", "http://plugin-daemon:8300"),
		EnableBash:            envBool("SUPERWORK_ENABLE_BASH", true),
		ApprovalEscalateAfter: time.Duration(envInt("SUPERWORK_APPROVAL_ESCALATE_MIN", 30)) * time.Minute,
		SandboxURL:            strings.TrimRight(env("SANDBOX_URL", ""), "/"),
		SandboxToken:          env("SANDBOX_TOKEN", "superwork-sandbox-token"),
		SMTPHost:              env("SUPERWORK_SMTP_HOST", env("SMTP_HOST", "")),
		SMTPPort:              envInt("SUPERWORK_SMTP_PORT", envInt("SMTP_PORT", 25)),
		SMTPUser:              env("SUPERWORK_SMTP_USER", env("SMTP_USER", "")),
		SMTPPass:              env("SUPERWORK_SMTP_PASS", env("SMTP_PASS", "")),
		SMTPFrom:              env("SUPERWORK_SMTP_FROM", env("SMTP_FROM", "")),
		SMTPTLS:               strings.ToLower(env("SUPERWORK_SMTP_TLS", env("SMTP_TLS", "none"))),
	}
	if raw := strings.TrimSpace(os.Getenv("HTTP_ALLOWLIST")); raw != "" {
		for _, h := range strings.Split(raw, ",") {
			if h = strings.TrimSpace(h); h != "" {
				c.HTTPAllowlist = append(c.HTTPAllowlist, h)
			}
		}
	}
	if c.JWTSecret == "" {
		if c.DevMode {
			c.JWTSecret = "dev-insecure-jwt-secret-change-me"
		} else {
			return nil, fmt.Errorf("JWT_SECRET is required (set SUPERWORK_DEV_MODE=true for local dev defaults)")
		}
	}
	mk := strings.TrimSpace(os.Getenv("MASTER_KEY"))
	if mk == "" {
		if c.DevMode {
			c.MasterKey = []byte("0123456789abcdef0123456789abcdef")
		} else {
			return nil, fmt.Errorf("MASTER_KEY is required (base64 32-byte key)")
		}
	} else {
		b, err := base64.StdEncoding.DecodeString(mk)
		if err != nil || len(b) != 32 {
			return nil, fmt.Errorf("MASTER_KEY must be base64-encoded 32 bytes")
		}
		c.MasterKey = b
	}
	return c, nil
}

// GenerateKey returns base64 of n random bytes (used by install script helpers).
func GenerateKey(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}
