package models

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var knownSSMethods = []string{
	"aes-128-gcm",
	"aes-256-gcm",
	"chacha20-ietf-poly1305",
}

func NormalizeSSMethod(method string) string {
	m := strings.ToLower(strings.TrimSpace(method))
	m = strings.ReplaceAll(m, "_", "-")

	// Common aliases without hyphens
	switch strings.ReplaceAll(m, "-", "") {
	case "aes128gcm":
		m = "aes-128-gcm"
	case "aes256gcm":
		m = "aes-256-gcm"
	case "chacha20ietfpoly1305":
		m = "chacha20-ietf-poly1305"
	}

	// Some feeds append non-standard suffixes, e.g. "aes-256-gcm-test".
	for _, k := range knownSSMethods {
		if m == k {
			return m
		}
		if strings.HasPrefix(m, k+"-") {
			return k
		}
	}

	return m
}

type Proxy struct {
	ID          string    `json:"id" gorm:"primaryKey"`
	Protocol    string    `json:"protocol"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	Username    string    `json:"username,omitempty"`
	Password    string    `json:"password,omitempty"`
	URL         string    `json:"url"`
	Name        string    `json:"name,omitempty"`
	Country     string    `json:"country,omitempty"`
	Anonymity   string    `json:"anonymity,omitempty"`
	Latency     int64     `json:"latency"`
	SuccessCnt  int       `json:"success_count"`
	FailCnt     int       `json:"fail_count"`
	SuccessRate float64   `json:"success_rate"`
	Stability   float64   `json:"stability"`
	Score       float64   `json:"score"`
	Source      string    `json:"source"`
	Tags        string    `json:"tags,omitempty"`
	Extra       string    `json:"extra,omitempty" gorm:"type:text"`
	Enable      bool      `json:"enable" gorm:"default:true"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	LastCheckAt  time.Time `json:"last_check_at"`
}

type Subscribe struct {
	ID        string    `json:"id" gorm:"primaryKey"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Type      string    `json:"type"`
	ProxyCnt  int       `json:"proxy_count"`
	Enable    bool      `json:"enable" gorm:"default:true"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	LastFetch time.Time `json:"last_fetch"`
}

type CheckHistory struct {
	ID        string    `json:"id" gorm:"primaryKey"`
	ProxyID   string    `json:"proxy_id"`
	Latency   int64     `json:"latency"`
	Success   bool      `json:"success"`
	CheckTime time.Time `json:"check_time"`
}

func (p *Proxy) GenerateID() {
	// Include more fields to avoid collisions (same host:port but different params)
	key := fmt.Sprintf("%s://%s:%d|%s|%s|%s|%s", p.Protocol, p.Host, p.Port, p.Username, p.Password, p.Name, p.Extra)
	if p.URL != "" {
		key = key + "|" + p.URL
	}
	p.ID = fmt.Sprintf("%x", md5.Sum([]byte(key)))
}

func (p *Proxy) BuildURL() string {
	switch p.Protocol {
	case "ss":
		if p.Username != "" && p.Password != "" {
			p.URL = fmt.Sprintf("ss://%s:%s@%s:%d", p.Username, p.Password, p.Host, p.Port)
		} else {
			p.URL = fmt.Sprintf("ss://@%s:%d", p.Host, p.Port)
		}
	case "vmess":
		p.URL = p.buildVmessURL()
	case "trojan":
		p.URL = fmt.Sprintf("trojan://%s@%s:%d", p.Password, p.Host, p.Port)
	case "http", "https":
		if p.Username != "" && p.Password != "" {
			p.URL = fmt.Sprintf("%s://%s:%s@%s:%d", p.Protocol, p.Username, p.Password, p.Host, p.Port)
		} else {
			p.URL = fmt.Sprintf("%s://%s:%d", p.Protocol, p.Host, p.Port)
		}
	case "socks5":
		if p.Username != "" && p.Password != "" {
			p.URL = fmt.Sprintf("socks5://%s:%s@%s:%d", p.Username, p.Password, p.Host, p.Port)
		} else {
			p.URL = fmt.Sprintf("socks5://%s:%d", p.Host, p.Port)
		}
	}
	return p.URL
}

func (p *Proxy) buildVmessURL() string {
	jsonStr := fmt.Sprintf(`{"v":"2","ps":"%s","add":"%s","port":"%d","id":"%s","aid":"0","net":"%s","type":"none","host":"","path":"","tls":""}`,
		p.Name, p.Host, p.Port, p.Username, p.Password)
	return "vmess://" + base64Encode(jsonStr)
}

func base64Encode(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func ParseProxyURL(urlStr string) (*Proxy, error) {
	if strings.HasPrefix(urlStr, "ss://") {
		return parseSS(urlStr)
	} else if strings.HasPrefix(urlStr, "vmess://") {
		return parseVMess(urlStr)
	} else if strings.HasPrefix(urlStr, "trojan://") {
		return parseTrojan(urlStr)
	} else if strings.HasPrefix(urlStr, "http://") {
		return parseHTTP(urlStr, "http")
	} else if strings.HasPrefix(urlStr, "https://") {
		return parseHTTP(urlStr, "https")
	} else if strings.HasPrefix(urlStr, "socks5://") {
		return parseSOCKS5(urlStr)
	}
	
	return nil, fmt.Errorf("unsupported protocol")
}

func parseSS(urlStr string) (*Proxy, error) {
	proxy := &Proxy{Protocol: "ss"}
	urlStr = strings.TrimPrefix(urlStr, "ss://")
	
	if idx := strings.Index(urlStr, "#"); idx != -1 {
		proxy.Name, _ = url.QueryUnescape(urlStr[idx+1:])
		urlStr = urlStr[:idx]
	}
	
	decodedBytes, err := base64.StdEncoding.DecodeString(urlStr)
	if err != nil {
		decodedBytes, err = base64.RawStdEncoding.DecodeString(urlStr)
		if err != nil {
			return nil, err
		}
	}
	decoded := string(decodedBytes)
	
	if idx := strings.LastIndex(decoded, "@"); idx != -1 {
		userInfo := decoded[:idx]
		hostPart := decoded[idx+1:]
		
		if hidx := strings.LastIndex(hostPart, ":"); hidx != -1 {
			proxy.Host = hostPart[:hidx]
			fmt.Sscanf(hostPart[hidx+1:], "%d", &proxy.Port)
		}
		
		if cidx := strings.Index(userInfo, ":"); cidx != -1 {
			proxy.Username = NormalizeSSMethod(userInfo[:cidx])
			proxy.Password = userInfo[cidx+1:]
		}
	}
	
	proxy.GenerateID()
	proxy.BuildURL()
	return proxy, nil
}

func parseVMess(urlStr string) (*Proxy, error) {
	proxy := &Proxy{Protocol: "vmess"}
	urlStr = strings.TrimPrefix(urlStr, "vmess://")
	
	data, err := base64.StdEncoding.DecodeString(urlStr)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(urlStr)
		if err != nil {
			data, err = base64.URLEncoding.DecodeString(urlStr)
			if err != nil {
				data, err = base64.RawURLEncoding.DecodeString(urlStr)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	
	var cfg map[string]interface{}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	
	if v, ok := cfg["add"].(string); ok {
		proxy.Host = v
	}
	if v, ok := cfg["port"]; ok {
		switch t := v.(type) {
		case float64:
			proxy.Port = int(t)
		case int:
			proxy.Port = t
		case int64:
			proxy.Port = int(t)
		case string:
			if p, err := strconv.Atoi(t); err == nil {
				proxy.Port = p
			}
		}
	}
	if v, ok := cfg["id"].(string); ok {
		proxy.Username = v
	}
	if v, ok := cfg["ps"].(string); ok {
		proxy.Name = v
	}
	if v, ok := cfg["net"].(string); ok {
		proxy.Password = v
	}
	
	proxy.GenerateID()
	proxy.BuildURL()
	return proxy, nil
}

func parseTrojan(urlStr string) (*Proxy, error) {
	proxy := &Proxy{Protocol: "trojan"}
	u, err := url.Parse(urlStr)
	if err != nil {
		return nil, err
	}
	proxy.Host = u.Hostname()
	if p, err := strconv.Atoi(u.Port()); err == nil {
		proxy.Port = p
	}
	if u.User != nil {
		// trojan://password@host:port
		proxy.Password = u.User.Username()
	}
	if u.Fragment != "" {
		proxy.Name, _ = url.QueryUnescape(u.Fragment)
	}
	proxy.GenerateID()
	proxy.BuildURL()
	return proxy, nil
}

func parseHTTP(urlStr string, proto string) (*Proxy, error) {
	proxy := &Proxy{Protocol: proto}
	u, err := url.Parse(urlStr)
	if err != nil {
		return nil, err
	}
	proxy.Host = u.Hostname()
	proxy.Port, _ = strconv.Atoi(u.Port())
	if u.User != nil {
		proxy.Username = u.User.Username()
		proxy.Password, _ = u.User.Password()
	}
	
	proxy.GenerateID()
	proxy.BuildURL()
	return proxy, nil
}

func parseSOCKS5(urlStr string) (*Proxy, error) {
	proxy := &Proxy{Protocol: "socks5"}
	u, err := url.Parse(urlStr)
	if err != nil {
		return nil, err
	}
	proxy.Host = u.Hostname()
	proxy.Port, _ = strconv.Atoi(u.Port())
	if u.User != nil {
		proxy.Username = u.User.Username()
		proxy.Password, _ = u.User.Password()
	}
	
	proxy.GenerateID()
	proxy.BuildURL()
	return proxy, nil
}
