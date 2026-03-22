package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/armon/go-socks5"
	sscore "github.com/shadowsocks/go-shadowsocks2/core"
	sssocks "github.com/shadowsocks/go-shadowsocks2/socks"
	"golang.org/x/net/proxy"

	"proxy-pool/internal/config"
	"proxy-pool/internal/models"
	"proxy-pool/internal/storage"
)

type Manager struct {
	cfg     *config.GatewayConfig
	store   *storage.Storage
	mu      sync.RWMutex
	current *models.Proxy
	mode    string
	rr      uint64
	cacheMu sync.Mutex
	cache   struct {
		until   time.Time
		proxies []*models.Proxy
	}
	stopCh  chan struct{}
}

func NewManager(cfg *config.GatewayConfig) *Manager {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = "best"
	}
	if cfg.RotateInterval == 0 {
		cfg.RotateInterval = 5 * time.Minute
	}
	return &Manager{
		cfg:    cfg,
		store:  storage.NewStorage(),
		mode:   mode,
		stopCh: make(chan struct{}),
	}
}

func (m *Manager) Start() {
	if !m.cfg.Enabled {
		return
	}
	// initial pick
	_ = m.PickNow()

	if m.mode != "rotate" {
		return
	}

	ticker := time.NewTicker(m.cfg.RotateInterval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_ = m.PickNow()
			case <-m.stopCh:
				return
			}
		}
	}()
}

func (m *Manager) Stop() {
	select {
	case <-m.stopCh:
		return
	default:
		close(m.stopCh)
	}
}

func (m *Manager) Current() *models.Proxy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.current == nil {
		return nil
	}
	copy := *m.current
	return &copy
}

func (m *Manager) PickNow() error {
	proxies, err := m.listSupported()
	if err != nil {
		return err
	}
	if len(proxies) == 0 {
		return errors.New("no proxies available")
	}

	var chosen *models.Proxy
	if m.mode == "rotate" {
		m.mu.RLock()
		curID := ""
		if m.current != nil {
			curID = m.current.ID
		}
		m.mu.RUnlock()

		idx := 0
		for i, p := range proxies {
			if p.ID == curID {
				idx = i + 1
				break
			}
		}
		chosen = proxies[idx%len(proxies)]
	} else {
		chosen = proxies[0]
	}

	m.mu.Lock()
	m.current = chosen
	m.mu.Unlock()
	return nil
}

func (m *Manager) listSupported() ([]*models.Proxy, error) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()

	if time.Now().Before(m.cache.until) && len(m.cache.proxies) > 0 {
		return m.cache.proxies, nil
	}

	proxies, err := m.store.GetAllProxies()
	if err != nil {
		return nil, err
	}
	supported := make([]*models.Proxy, 0, len(proxies))
	for _, p := range proxies {
		switch p.Protocol {
		case "socks5", "http", "https", "ss", "trojan":
			supported = append(supported, p)
		}
	}
	if len(supported) == 0 {
		m.cache.until = time.Now().Add(3 * time.Second)
		m.cache.proxies = nil
		return nil, errors.New("no supported upstream proxies available")
	}

	// Prefer proxies with higher score.
	sort.SliceStable(supported, func(i, j int) bool {
		if supported[i].Score == supported[j].Score {
			return supported[i].UpdatedAt.After(supported[j].UpdatedAt)
		}
		return supported[i].Score > supported[j].Score
	})

	m.cache.until = time.Now().Add(10 * time.Second)
	m.cache.proxies = supported
	return supported, nil
}

// DialViaCurrent establishes a TCP connection to dst via the current upstream proxy.
func (m *Manager) DialViaCurrent(network, addr string) (net.Conn, error) {
	if network != "tcp" {
		return nil, fmt.Errorf("unsupported network: %s", network)
	}
	if m.mode == "per_request" {
		proxies, err := m.listSupported()
		if err != nil {
			return nil, err
		}
		idx := int(atomic.AddUint64(&m.rr, 1) % uint64(len(proxies)))
		m.mu.Lock()
		m.current = proxies[idx]
		m.mu.Unlock()
	}

	up := m.Current()
	if up == nil {
		if err := m.PickNow(); err != nil {
			return nil, err
		}
		up = m.Current()
	}
	if up == nil {
		return nil, errors.New("no upstream selected")
	}

	switch up.Protocol {
	case "socks5":
		return dialViaSocks5(up, addr)
	case "http", "https":
		return dialViaHTTPProxy(up, addr)
	case "ss":
		return dialViaSS(up, addr)
	case "trojan":
		return dialViaTrojan(up, addr)
	default:
		return nil, fmt.Errorf("unsupported upstream protocol: %s", up.Protocol)
	}
}

func dialViaSocks5(p *models.Proxy, addr string) (net.Conn, error) {
	proxyAddr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	var auth *proxy.Auth
	if p.Username != "" {
		auth = &proxy.Auth{User: p.Username, Password: p.Password}
	}
	d, err := proxy.SOCKS5("tcp", proxyAddr, auth, proxy.Direct)
	if err != nil {
		return nil, err
	}
	return d.Dial("tcp", addr)
}

func dialViaHTTPProxy(p *models.Proxy, addr string) (net.Conn, error) {
	// Very small CONNECT implementation.
	proxyAddr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	conn, err := net.DialTimeout("tcp", proxyAddr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\n\r\n", addr, addr)
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	buf := make([]byte, 256)
	n, err := conn.Read(buf)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !strings.Contains(string(buf[:n]), "200") {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy connect failed")
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func dialViaSS(p *models.Proxy, addr string) (net.Conn, error) {
	serverAddr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	conn, err := net.DialTimeout("tcp", serverAddr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	method := models.NormalizeSSMethod(p.Username)
	ciph, err := sscore.PickCipher(method, nil, p.Password)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	conn = ciph.StreamConn(conn)
	addrBytes := sssocks.ParseAddr(addr)
	if addrBytes == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid addr")
	}
	if _, err := conn.Write(addrBytes); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func dialViaTrojan(p *models.Proxy, addr string) (net.Conn, error) {
	serverAddr := net.JoinHostPort(p.Host, fmt.Sprintf("%d", p.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", serverAddr, &tls.Config{ServerName: p.Host, InsecureSkipVerify: true})
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	// password sha224 hex
	h := sha256.New224()
	_, _ = h.Write([]byte(p.Password))
	pass := hex.EncodeToString(h.Sum(nil))

	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	port, _ := strconv.Atoi(portStr)

	buf := make([]byte, 0, 128)
	buf = append(buf, []byte(pass)...)
	buf = append(buf, '\r', '\n')
	buf = append(buf, 0x01) // CONNECT
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			buf = append(buf, 0x01)
			buf = append(buf, ip4...)
		} else {
			buf = append(buf, 0x04)
			buf = append(buf, ip.To16()...)
		}
	} else {
		buf = append(buf, 0x03)
		buf = append(buf, byte(len(host)))
		buf = append(buf, []byte(host)...)
	}
	portBuf := make([]byte, 2)
	binary.BigEndian.PutUint16(portBuf, uint16(port))
	buf = append(buf, portBuf...)
	buf = append(buf, '\r', '\n')

	if _, err := conn.Write(buf); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

type Server struct {
	cfg     *config.GatewayConfig
	manager *Manager
	server  *socks5.Server
}

func NewServer(cfg *config.GatewayConfig, manager *Manager) (*Server, error) {
	var auth socks5.CredentialStore
	if cfg.Username != "" {
		auth = socks5.StaticCredentials{cfg.Username: cfg.Password}
	}

	conf := &socks5.Config{
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return manager.DialViaCurrent(network, addr)
		},
	}
	if auth != nil {
		conf.Credentials = auth
	}

	s, err := socks5.New(conf)
	if err != nil {
		return nil, err
	}

	return &Server{cfg: cfg, manager: manager, server: s}, nil
}

func (s *Server) Start() error {
	if !s.cfg.Enabled {
		return nil
	}
	ln, err := net.Listen("tcp", s.cfg.Socks5ListenAddr())
	if err != nil {
		return err
	}
	go func() {
		_ = s.server.Serve(ln)
	}()
	return nil
}

func (s *Server) Socks5Addr() string {
	return s.cfg.Socks5ListenAddr()
}
