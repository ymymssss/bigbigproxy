package checker

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"strconv"
	"strings"
	"sync"
	"time"

	sscore "github.com/shadowsocks/go-shadowsocks2/core"
	sssocks "github.com/shadowsocks/go-shadowsocks2/socks"
	"golang.org/x/net/proxy"

	"proxy-pool/internal/config"
	"proxy-pool/internal/models"
	"proxy-pool/internal/scorer"
	"proxy-pool/internal/storage"
)

type Checker struct {
	client   *http.Client
	cfg      *config.CheckerConfig
	scorer   *scorer.Scorer
	storage  *storage.Storage
	stopCh   chan struct{}
	running  int32

	statusMu sync.RWMutex
	status   CheckAllStatus
}

type CheckAllStatus struct {
	Running     bool      `json:"running"`
	Total       int64     `json:"total"`
	Done        int64     `json:"done"`
	Success     int64     `json:"success"`
	Fail        int64     `json:"fail"`
	Concurrency int       `json:"concurrency"`
	StartedAt   time.Time `json:"started_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Message     string    `json:"message,omitempty"`
}

func NewChecker(cfg *config.CheckerConfig, s *scorer.Scorer) *Checker {
	return &Checker{
		client: &http.Client{
			Timeout: time.Duration(cfg.Timeout) * time.Millisecond,
		},
		cfg:     cfg,
		scorer:  s,
		storage: storage.NewStorage(),
		stopCh:  make(chan struct{}),
	}
}

func (c *Checker) Start() {
	ticker := time.NewTicker(time.Duration(c.cfg.Interval) * time.Second)
	go c.CheckAll()
	go func() {
		for {
			select {
			case <-ticker.C:
				c.CheckAll()
			case <-c.stopCh:
				ticker.Stop()
				return
			}
		}
	}()
}

func (c *Checker) GetCheckAllStatus() CheckAllStatus {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	return c.status
}

// StartCheckAll starts a background full check with a specified concurrency.
// Returns current status. If another run is active, returns an error.
func (c *Checker) StartCheckAll(concurrency int) (CheckAllStatus, error) {
	if concurrency <= 0 {
		concurrency = 5
	}
	if concurrency > 50 {
		concurrency = 50
	}
	if !atomic.CompareAndSwapInt32(&c.running, 0, 1) {
		st := c.GetCheckAllStatus()
		st.Message = "already running"
		return st, fmt.Errorf("check-all already running")
	}

	now := time.Now()
	c.statusMu.Lock()
	c.status = CheckAllStatus{
		Running:     true,
		Total:       0,
		Done:        0,
		Success:     0,
		Fail:        0,
		Concurrency: concurrency,
		StartedAt:   now,
		UpdatedAt:   now,
		Message:     "started",
	}
	c.statusMu.Unlock()

	go func() {
		defer atomic.StoreInt32(&c.running, 0)
		c.runCheckAll(concurrency)
		c.statusMu.Lock()
		c.status.Running = false
		c.status.UpdatedAt = time.Now()
		c.status.Message = "finished"
		c.statusMu.Unlock()
	}()

	return c.GetCheckAllStatus(), nil
}

func (c *Checker) Stop() {
	close(c.stopCh)
}

func (c *Checker) CheckAll() {
	// Periodic background check. Uses configured concurrency.
	// We intentionally run periodic checks at a low concurrency to avoid
	// hammering the network/CPU.
	_, _ = c.StartCheckAll(5)
}

func (c *Checker) runCheckAll(concurrency int) {
	proxies, err := c.storage.GetAllProxies()
	if err != nil {
		c.statusMu.Lock()
		c.status.Message = "failed to list proxies"
		c.status.UpdatedAt = time.Now()
		c.statusMu.Unlock()
		return
	}

	c.statusMu.Lock()
	c.status.Total = int64(len(proxies))
	c.status.UpdatedAt = time.Now()
	c.statusMu.Unlock()

	semaphore := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for _, p := range proxies {
		wg.Add(1)
		go func(proxy *models.Proxy) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			latency, success := c.CheckProxy(proxy)
			_ = c.storage.UpdateProxyStats(proxy.ID, latency, success)
			if !success {
				c.deleteIfTooManyFails(proxy.ID)
			}
			_ = c.scorer.UpdateScore(proxy.ID)

			c.statusMu.Lock()
			c.status.Done++
			if success {
				c.status.Success++
			} else {
				c.status.Fail++
			}
			c.status.UpdatedAt = time.Now()
			c.statusMu.Unlock()
		}(p)
	}

	wg.Wait()
}

func (c *Checker) CheckProxy(proxy *models.Proxy) (int64, bool) {
	start := time.Now()

	if proxy.Host == "" || proxy.Port == 0 {
		return 0, false
	}

	scheme, thost, tport, tpath := c.targetForCheck()

	switch proxy.Protocol {
	case "http", "https":
		// Native HTTP proxy test
		transport := &http.Transport{}
		transport.Proxy = func(req *http.Request) (*url.URL, error) {
			return url.Parse(proxy.URL)
		}

		client := &http.Client{
			Transport: transport,
			Timeout:   time.Duration(c.cfg.Timeout) * time.Millisecond,
		}

		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.cfg.Timeout)*time.Millisecond)
		defer cancel()

		req, _ := http.NewRequestWithContext(ctx, "GET", c.cfg.TargetURL, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0")

		resp, err := client.Do(req)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode < 500 {
				return time.Since(start).Milliseconds(), true
			}
		}
		return time.Since(start).Milliseconds(), false

	case "socks5":
		ok := c.checkThroughSocks5(proxy, scheme, thost, tport, tpath)
		return time.Since(start).Milliseconds(), ok
	case "ss":
		ok := c.checkThroughSS(proxy, scheme, thost, tport, tpath)
		return time.Since(start).Milliseconds(), ok
	case "trojan":
		ok := c.checkThroughTrojan(proxy, scheme, thost, tport, tpath)
		return time.Since(start).Milliseconds(), ok
	case "vmess":
		// TODO: full vmess handshake requires a dedicated implementation/library.
		return c.checkByTCP(proxy, start)
	default:
		return c.checkByTCP(proxy, start)
	}
}


func (c *Checker) checkByTCP(proxy *models.Proxy, start time.Time) (int64, bool) {
	addr := net.JoinHostPort(proxy.Host, fmt.Sprintf("%d", proxy.Port))
	conn, err := net.DialTimeout("tcp", addr, time.Duration(c.cfg.Timeout)*time.Millisecond)
	if err != nil {
		return int64(c.cfg.Timeout), false
	}
	_ = conn.Close()
	return time.Since(start).Milliseconds(), true
}

func (c *Checker) targetForCheck() (scheme, host string, port int, path string) {
	u, err := url.Parse(c.cfg.TargetURL)
	if err != nil {
		return "https", "www.google.com", 443, "/generate_204"
	}
	scheme = strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = "https"
	}
	host = u.Hostname()
	if host == "" {
		host = "www.google.com"
	}
	path = u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path = path + "?" + u.RawQuery
	}
	if p := u.Port(); p != "" {
		if v, err := strconv.Atoi(p); err == nil {
			port = v
		}
	}
	if port == 0 {
		if scheme == "http" {
			port = 80
		} else {
			port = 443
		}
	}
	return scheme, host, port, path
}

func (c *Checker) checkHTTPOverConn(conn net.Conn, scheme, host string, port int, path string) bool {
	_ = conn.SetDeadline(time.Now().Add(time.Duration(c.cfg.Timeout) * time.Millisecond))
	var rw net.Conn = conn
	if scheme == "https" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: host, InsecureSkipVerify: true})
		if err := tlsConn.Handshake(); err != nil {
			return false
		}
		rw = tlsConn
	}

	// Minimal HTTP request; expect an HTTP response line.
	req := fmt.Sprintf("HEAD %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: proxy-pool-checker\r\nConnection: close\r\n\r\n", path, host)
	if _, err := io.WriteString(rw, req); err != nil {
		return false
	}

	buf := make([]byte, 12)
	n, err := rw.Read(buf)
	if err != nil {
		return false
	}
	return strings.HasPrefix(string(buf[:n]), "HTTP/")
}

func (c *Checker) checkThroughSocks5(p *models.Proxy, scheme, host string, port int, path string) bool {
	addr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	var auth *proxy.Auth
	if p.Username != "" {
		auth = &proxy.Auth{User: p.Username, Password: p.Password}
	}
	d, err := proxy.SOCKS5("tcp", addr, auth, proxy.Direct)
	if err != nil {
		return false
	}
	conn, err := d.Dial("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return false
	}
	defer conn.Close()
	return c.checkHTTPOverConn(conn, scheme, host, port, path)
}

func (c *Checker) checkThroughSS(p *models.Proxy, scheme, host string, port int, path string) bool {
	serverAddr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	conn, err := net.DialTimeout("tcp", serverAddr, time.Duration(c.cfg.Timeout)*time.Millisecond)
	if err != nil {
		return false
	}

	// In this project model: for Clash ss nodes we store cipher in Username and password in Password.
	method := models.NormalizeSSMethod(p.Username)
	ciph, err := sscore.PickCipher(method, nil, p.Password)
	if err != nil {
		_ = conn.Close()
		return false
	}
	conn = ciph.StreamConn(conn)

	target := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	addr := sssocks.ParseAddr(target)
	if addr == nil {
		_ = conn.Close()
		return false
	}
	if _, err := conn.Write(addr); err != nil {
		_ = conn.Close()
		return false
	}

	defer conn.Close()
	return c.checkHTTPOverConn(conn, scheme, host, port, path)
}

func (c *Checker) checkThroughTrojan(p *models.Proxy, scheme, host string, port int, path string) bool {
	serverAddr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	dialer := &net.Dialer{Timeout: time.Duration(c.cfg.Timeout) * time.Millisecond}
	conn, err := tls.DialWithDialer(dialer, "tcp", serverAddr, &tls.Config{ServerName: p.Host, InsecureSkipVerify: true})
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Duration(c.cfg.Timeout) * time.Millisecond))

	h := sha256.New224()
	_, _ = h.Write([]byte(p.Password))
	pass := hex.EncodeToString(h.Sum(nil))
	// build trojan request: CONNECT to target host:port
	req := make([]byte, 0, 64)
	req = append(req, []byte(pass)...)
	req = append(req, '\r', '\n')

	req = append(req, 0x01) // CMD CONNECT
	// ATYP + DST.ADDR
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		req = append(req, 0x03)
		req = append(req, byte(len(host)))
		req = append(req, []byte(host)...)
	}
	// DST.PORT
	portBuf := make([]byte, 2)
	binary.BigEndian.PutUint16(portBuf, uint16(port))
	req = append(req, portBuf...)
	req = append(req, '\r', '\n')

	if _, err := conn.Write(req); err != nil {
		return false
	}

	return c.checkHTTPOverConn(conn, scheme, host, port, path)
}


func (c *Checker) CheckSingle(id string) (int64, bool, error) {
	proxy, err := c.storage.GetProxy(id)
	if err != nil {
		return 0, false, err
	}

	latency, success := c.CheckProxy(proxy)
	_ = c.storage.UpdateProxyStats(id, latency, success)
	if !success {
		c.deleteIfTooManyFails(id)
	}
	_ = c.scorer.UpdateScore(proxy.ID)

	return latency, success, nil
}

func (c *Checker) deleteIfTooManyFails(id string) {
	threshold := c.cfg.DeleteAfterFailures
	if threshold <= 0 {
		threshold = 2
	}
	proxy, err := c.storage.GetProxy(id)
	if err != nil {
		return
	}
	if proxy.FailCnt >= threshold {
		_ = c.storage.DeleteProxy(id)
	}
}
