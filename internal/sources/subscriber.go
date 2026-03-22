package sources

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"proxy-pool/internal/config"
	"proxy-pool/internal/models"

	"gopkg.in/yaml.v3"
)

type Subscriber struct {
	client *http.Client
	cfg    *config.ImporterConfig
}

func NewSubscriber(cfg *config.ImporterConfig) *Subscriber {
	return &Subscriber{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
		cfg: cfg,
	}
}

func (s *Subscriber) FetchSubscription(url string) ([]*models.Proxy, string, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "ClashForAndroid/2.5.12")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusFound {
		return nil, "", fmt.Errorf("status code: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}

	content := string(body)

	content = DecodeBase64Subs(content)

	subType := s.detectType(content)

	proxies, err := s.parseContent(content, subType)
	if err != nil {
		return nil, subType, err
	}

	return proxies, subType, nil
}

func (s *Subscriber) FetchAllSubscriptions(subs []config.SubscribeConfig) ([]*models.Proxy, error) {
	var wg sync.WaitGroup
	results := make(chan *SubscriptionResult, len(subs))
	semaphore := make(chan struct{}, s.cfg.Concurrency)

	for _, sub := range subs {
		if !sub.Enabled || sub.URL == "" {
			continue
		}
		wg.Add(1)
		go func(sub config.SubscribeConfig) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			proxies, subType, err := s.FetchSubscription(sub.URL)
			results <- &SubscriptionResult{
				Name:    sub.Name,
				URL:     sub.URL,
				Type:    subType,
				Proxies: proxies,
				Error:   err,
			}
		}(sub)
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	proxyMap := make(map[string]*models.Proxy)
	for result := range results {
		if result.Error != nil {
			continue
		}
		for _, p := range result.Proxies {
			p.Source = result.Name
			if existing, ok := proxyMap[p.ID]; ok {
				if p.Score > existing.Score {
					proxyMap[p.ID] = p
				}
			} else {
				proxyMap[p.ID] = p
			}
		}
	}

	proxies := make([]*models.Proxy, 0, len(proxyMap))
	for _, p := range proxyMap {
		proxies = append(proxies, p)
	}

	return proxies, nil
}

type SubscriptionResult struct {
	Name    string
	URL     string
	Type    string
	Proxies []*models.Proxy
	Error   error
}

func (s *Subscriber) detectType(content string) string {
	content = strings.TrimSpace(content)
	
	if strings.HasPrefix(content, "vmess://") || strings.HasPrefix(content, "v2ray") {
		return "vmess"
	}
	if strings.HasPrefix(content, "ss://") {
		return "ss"
	}
	if strings.HasPrefix(content, "trojan://") || strings.HasPrefix(content, "trojan-go") {
		return "trojan"
	}
	if strings.Contains(content, "proxies:") && (strings.Contains(content, "proxy-groups:") || strings.Contains(content, "rules:") || strings.Contains(content, "proxy-providers:")) {
		return "clash"
	}
	if strings.HasPrefix(content, "{") || strings.HasPrefix(content, "[") {
		var jsonData interface{}
		if err := json.Unmarshal([]byte(content), &jsonData); err == nil {
			if m, ok := jsonData.(map[string]interface{}); ok {
				if _, ok := m["add"]; ok {
					return "vmess"
				}
				if _, ok := m["configs"]; ok {
					return "surge"
				}
			}
		}
	}
	
	if isBase64(content) && !strings.Contains(content, ":") {
		return "base64"
	}
	
	return "unknown"
}

func isBase64(s string) bool {
	if len(s) < 10 {
		return false
	}
	base64Chars := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/="
	for _, c := range s {
		if !strings.ContainsRune(base64Chars, c) && c != '=' && c != '\n' && c != '\r' {
			return false
		}
	}
	return true
}

func (s *Subscriber) parseContent(content string, subType string) ([]*models.Proxy, error) {
	switch subType {
	case "clash":
		return s.parseClash(content)
	case "vmess", "ss", "trojan":
		return s.parseRaw(content)
	case "surge":
		return s.parseSurge(content)
	case "base64":
		decoded := DecodeBase64Subs(content)
		return s.parseContent(decoded, s.detectType(decoded))
	default:
		lines := strings.Split(content, "\n")
		return s.parseLines(lines)
	}
}

func (s *Subscriber) parseClash(content string) ([]*models.Proxy, error) {
	var yamlData map[string]interface{}
	if err := yaml.Unmarshal([]byte(content), &yamlData); err != nil {
		return nil, err
	}

	var proxies []*models.Proxy
	if p, ok := yamlData["proxies"].([]interface{}); ok {
		for _, v := range p {
			if m, ok := v.(map[string]interface{}); ok {
				proxy := s.clashProxyToModel(m)
				if proxy != nil {
					proxies = append(proxies, proxy)
				}
			}
		}
	}

	return proxies, nil
}

func (s *Subscriber) clashProxyToModel(m map[string]interface{}) *models.Proxy {
	proxy := &models.Proxy{}

	// Preserve full Clash proxy definition for re-export.
	if b, err := json.Marshal(m); err == nil {
		proxy.Extra = string(b)
	}

	mt, _ := m["type"].(string)
	switch mt {
	case "ss":
		proxy.Protocol = "ss"
		if n, ok := m["name"].(string); ok {
			proxy.Name = n
		}
		if n, ok := m["server"].(string); ok {
			proxy.Host = n
		}
		if n, ok := m["port"].(float64); ok {
			proxy.Port = int(n)
		}
		if n, ok := m["password"].(string); ok {
			proxy.Password = n
		}
		if n, ok := m["cipher"].(string); ok {
			proxy.Username = n
		}
	case "vmess":
		proxy.Protocol = "vmess"
		if n, ok := m["name"].(string); ok {
			proxy.Name = n
		}
		if n, ok := m["server"].(string); ok {
			proxy.Host = n
		}
		if n, ok := m["port"].(float64); ok {
			proxy.Port = int(n)
		}
		if n, ok := m["uuid"].(string); ok {
			proxy.Username = n
		}
		if n, ok := m["alterId"].(float64); ok {
			proxy.Password = fmt.Sprintf("%d", int(n))
		}
	case "trojan":
		proxy.Protocol = "trojan"
		if n, ok := m["name"].(string); ok {
			proxy.Name = n
		}
		if n, ok := m["server"].(string); ok {
			proxy.Host = n
		}
		if n, ok := m["port"].(float64); ok {
			proxy.Port = int(n)
		}
		if n, ok := m["password"].(string); ok {
			proxy.Password = n
		}
	default:
		return nil
	}

	if proxy.Name == "" {
		proxy.Name = fmt.Sprintf("%s-%s:%d", proxy.Protocol, proxy.Host, proxy.Port)
	}

	proxy.GenerateID()
	proxy.BuildURL()
	return proxy
}

func (s *Subscriber) parseSurge(content string) ([]*models.Proxy, error) {
	var proxies []*models.Proxy
	lines := strings.Split(content, "\n")
	
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Proxy") || strings.HasPrefix(line, " vmess") || strings.HasPrefix(line, " ss") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) < 2 {
				continue
			}
			value := strings.TrimSpace(parts[1])
			proxy, err := models.ParseProxyURL(value)
			if err == nil && proxy != nil {
				proxies = append(proxies, proxy)
			}
		}
	}

	return proxies, nil
}

func (s *Subscriber) parseRaw(content string) ([]*models.Proxy, error) {
	lines := strings.Split(content, "\n")
	return s.parseLines(lines)
}

func (s *Subscriber) parseLines(lines []string) ([]*models.Proxy, error) {
	var proxies []*models.Proxy
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.Contains(line, "://") {
			proxy, err := models.ParseProxyURL(line)
			if err == nil && proxy != nil {
				proxies = append(proxies, proxy)
			}
		} else if strings.Count(line, ":") >= 3 {
			parts := strings.Split(line, ":")
			if len(parts) >= 4 {
				proxy := &models.Proxy{
					Host:     parts[0],
					Username: parts[1],
					Password: parts[2],
				}
				fmt.Sscanf(parts[3], "%d", &proxy.Port)
				proxy.Protocol = "http"
				proxy.GenerateID()
				proxy.BuildURL()
				proxies = append(proxies, proxy)
			}
		}
	}
	return proxies, nil
}

func DecodeBase64Subs(content string) string {
	data, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(content)
		if err != nil {
			return content
		}
	}
	return string(data)
}

func GenerateSubID(url string) string {
	return fmt.Sprintf("%x", md5.Sum([]byte(url)))
}
