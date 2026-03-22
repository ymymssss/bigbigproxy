package exporter

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"proxy-pool/internal/models"
	"proxy-pool/internal/storage"
	"gopkg.in/yaml.v3"
)

type Exporter struct {
	storage *storage.Storage
}

func NewExporter() *Exporter {
	return &Exporter{
		storage: storage.NewStorage(),
	}
}

// GatewayHint is used by handler to optionally inject a gateway node into Clash export.
type GatewayHint struct {
	Enabled bool
	Host    string
	Port    int
	Name    string
	User    string
	Pass    string
}

type ExportOptions struct {
	Format     string
	Protocols  []string
	ScoreMin   float64
	Limit      int
	Country    string
	Token      string
}

func (e *Exporter) Export(opts ExportOptions) (string, error) {
	return e.ExportWithGateway(opts, GatewayHint{})
}

func (e *Exporter) ExportWithGateway(opts ExportOptions, gw GatewayHint) (string, error) {
	filter := storage.ProxyFilter{
		Protocols: opts.Protocols,
		ScoreMin:  opts.ScoreMin,
		Limit:     opts.Limit,
		Country:   opts.Country,
	}

	proxies, err := e.storage.GetProxiesByFilter(filter)
	if err != nil {
		return "", err
	}

	switch strings.ToLower(opts.Format) {
	case "clash":
		return e.exportClash(proxies, gw)
	case "surge":
		return e.exportSurge(proxies)
	case "proxy":
		return e.exportRaw(proxies)
	default:
		return e.exportRaw(proxies)
	}
}

func (e *Exporter) exportClash(proxies []*models.Proxy, gw GatewayHint) (string, error) {
	names := make([]string, 0, len(proxies))
	nameSeen := map[string]int{}
	for _, p := range proxies {
		n := strings.TrimSpace(p.Name)
		if n == "" {
			n = fmt.Sprintf("%s-%s:%d", p.Protocol, p.Host, p.Port)
		}
		nameSeen[n]++
		if nameSeen[n] > 1 {
			n = fmt.Sprintf("%s (%d)", n, nameSeen[n])
		}
		p.Name = n
		names = append(names, n)
	}

	clashProxies := e.convertToClashProxies(proxies)
	if gw.Enabled && gw.Host != "" && gw.Port > 0 {
		name := gw.Name
		if name == "" {
			name = "Auto - ProxyPool Gateway"
		}
		node := map[string]interface{}{
			"name":   name,
			"type":   "socks5",
			"server": gw.Host,
			"port":   gw.Port,
		}
		if gw.User != "" {
			node["username"] = gw.User
			node["password"] = gw.Pass
		}
		clashProxies = append([]map[string]interface{}{node}, clashProxies...)
		names = append([]string{name}, names...)
	}

	config := map[string]interface{}{
		"port": 7890,
		"socks-port": 7891,
		"redir-port": 7892,
		"allow-lan": true,
		"mode": "rule",
		"log-level": "info",
		"external-controller": "0.0.0.0:9090",
		"proxies": clashProxies,
		"proxy-groups": []map[string]interface{}{
			{
				"name": "auto",
				"type": "select",
				"proxies": append([]string{"DIRECT"}, names...),
			},
		},
		"rules": []string{
			"MATCH,auto",
		},
	}

	data, err := yaml.Marshal(config)
	if err != nil {
		return "", err
	}

	return string(data), nil
}

func (e *Exporter) convertToClashProxies(proxies []*models.Proxy) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(proxies))
	for _, p := range proxies {
		if p.Extra != "" {
			var m map[string]interface{}
			if err := json.Unmarshal([]byte(p.Extra), &m); err == nil {
				m["name"] = p.Name
				result = append(result, m)
				continue
			}
		}
		switch p.Protocol {
		case "ss":
			result = append(result, map[string]interface{}{
				"name":     p.Name,
				"type":     "ss",
				"server":   p.Host,
				"port":     p.Port,
				"cipher":   models.NormalizeSSMethod(p.Username),
				"password": p.Password,
			})
		case "vmess":
			result = append(result, map[string]interface{}{
				"name":     p.Name,
				"type":     "vmess",
				"server":   p.Host,
				"port":     p.Port,
				"uuid":     p.Username,
				"alterId":  0,
				"cipher":   "auto",
			})
		case "trojan":
			result = append(result, map[string]interface{}{
				"name":     p.Name,
				"type":     "trojan",
				"server":   p.Host,
				"port":     p.Port,
				"password": p.Password,
			})
		}
	}
	return result
}

func (e *Exporter) exportSurge(proxies []*models.Proxy) (string, error) {
	var lines []string
	lines = append(lines, "[Proxy]")
	for _, p := range proxies {
		lines = append(lines, fmt.Sprintf("%s = %s", p.Name, p.URL))
	}
	lines = append(lines, "\n[Proxy Group]")
	lines = append(lines, "auto = select, auto")
	for _, p := range proxies {
		lines = append(lines, fmt.Sprintf("auto += %s", p.Name))
	}
	lines = append(lines, "\n[Rule]")
	lines = append(lines, "MATCH,auto")

	return strings.Join(lines, "\n"), nil
}

func (e *Exporter) exportRaw(proxies []*models.Proxy) (string, error) {
	var lines []string
	for _, p := range proxies {
		lines = append(lines, p.URL)
	}
	return strings.Join(lines, "\n"), nil
}

func (e *Exporter) ExportBase64(opts ExportOptions) (string, error) {
	content, err := e.Export(opts)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString([]byte(content)), nil
}

func (e *Exporter) BuildExportURL(baseURL string, opts ExportOptions) string {
	params := []string{}
	if opts.Format != "" {
		params = append(params, fmt.Sprintf("format=%s", opts.Format))
	}
	if len(opts.Protocols) > 0 {
		params = append(params, fmt.Sprintf("protocols=%s", strings.Join(opts.Protocols, ",")))
	}
	if opts.ScoreMin > 0 {
		params = append(params, fmt.Sprintf("score_min=%.0f", opts.ScoreMin))
	}
	if opts.Limit > 0 {
		params = append(params, fmt.Sprintf("limit=%d", opts.Limit))
	}
	if opts.Country != "" {
		params = append(params, fmt.Sprintf("country=%s", opts.Country))
	}
	if opts.Token != "" {
		params = append(params, fmt.Sprintf("token=%s", opts.Token))
	}

	if len(params) > 0 {
		return fmt.Sprintf("%s/api/export?%s", strings.TrimSuffix(baseURL, "/"), strings.Join(params, "&"))
	}
	return fmt.Sprintf("%s/api/export", strings.TrimSuffix(baseURL, "/"))
}
