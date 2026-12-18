package cache

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client is a tiny RESP client for Valkey/Redis used only for rate limiting and health.
// It avoids a heavy dependency and stays functional in air-gapped deployments.
type Client struct {
	addr     string
	password string

	mu       sync.Mutex
	conn     net.Conn
	rd       *bufio.Reader
	degraded bool
}

func Open(addr, password string) *Client {
	c := &Client{addr: addr, password: password}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	if _, err := c.Ping(ctx); err != nil {
		c.degraded = true
	}
	return c
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) connect() error {
	if c.conn != nil {
		return nil
	}
	conn, err := net.DialTimeout("tcp", c.addr, 800*time.Millisecond)
	if err != nil {
		return err
	}
	c.conn = conn
	c.rd = bufio.NewReader(conn)
	if c.password != "" {
		if _, err := c.do("AUTH", c.password); err != nil {
			_ = conn.Close()
			c.conn = nil
			return err
		}
	}
	return nil
}

func (c *Client) do(args ...string) (string, error) {
	if c.conn == nil {
		if err := c.connect(); err != nil {
			return "", err
		}
	}
	_ = c.conn.SetDeadline(time.Now().Add(900 * time.Millisecond))
	var sb strings.Builder
	fmt.Fprintf(&sb, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&sb, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := c.conn.Write([]byte(sb.String())); err != nil {
		_ = c.conn.Close()
		c.conn = nil
		return "", err
	}
	line, err := c.rd.ReadString('\n')
	if err != nil {
		_ = c.conn.Close()
		c.conn = nil
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if strings.HasPrefix(line, "-") {
		return "", errors.New(strings.TrimPrefix(line, "-"))
	}
	return strings.TrimPrefix(line, "+:"), nil
}

func (c *Client) exec(ctx context.Context, args ...string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = ctx
	if c.degraded {
		// retry occasionally
		if time.Now().UnixNano()%20 != 0 {
			return "", errors.New("cache degraded")
		}
	}
	v, err := c.do(args...)
	if err != nil {
		c.degraded = true
		return "", err
	}
	c.degraded = false
	return v, nil
}

// Ping checks Valkey connectivity.
func (c *Client) Ping(ctx context.Context) (string, error) {
	return c.exec(ctx, "PING")
}

// IncrWindow increments a fixed-window counter. Returns the new count (or 0, err on failure).
func (c *Client) IncrWindow(ctx context.Context, key string, window time.Duration) (int64, error) {
	// window buckets by minute granularity by default; key includes unit.
	n, err := c.exec(ctx, "INCR", key)
	if err != nil {
		return 0, err
	}
	v, perr := strconv.ParseInt(n, 10, 64)
	if perr != nil {
		return 0, perr
	}
	if v == 1 {
		_, _ = c.exec(ctx, "EXPIRE", key, strconv.Itoa(int(window.Seconds())+1))
	}
	return v, nil
}

func (c *Client) Healthy(ctx context.Context) bool {
	_, err := c.Ping(ctx)
	return err == nil
}
