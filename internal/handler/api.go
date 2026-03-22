package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"proxy-pool/internal/checker"
	"proxy-pool/internal/config"
	"proxy-pool/internal/exporter"
	"proxy-pool/internal/gateway"
	"proxy-pool/internal/models"
	"proxy-pool/internal/scorer"
	"proxy-pool/internal/sources"
	"proxy-pool/internal/storage"
)

type Handler struct {
	storage    *storage.Storage
	exporter   *exporter.Exporter
	subscriber *sources.Subscriber
	checker    *checker.Checker
	gatewayMgr *gateway.Manager
	gatewaySrv *gateway.Server
	cfg        *config.Config
}

func NewHandler(cfg *config.Config) *Handler {
	s := scorer.NewScorer(&cfg.Scorer)
	c := checker.NewChecker(&cfg.Checker, s)
	c.Start()

	gm := gateway.NewManager(&cfg.Gateway)
	gm.Start()
	gs, _ := gateway.NewServer(&cfg.Gateway, gm)
	if gs != nil {
		_ = gs.Start()
	}
	
	return &Handler{
		storage:    storage.NewStorage(),
		exporter:   exporter.NewExporter(),
		subscriber: sources.NewSubscriber(&cfg.Importer),
		checker:    c,
		gatewayMgr: gm,
		gatewaySrv: gs,
		cfg:        cfg,
	}
}

func (h *Handler) RegisterRoutes(r *gin.Engine) {
	api := r.Group("/api")
	{
		api.GET("/proxies", h.GetProxies)
		api.POST("/proxies/check-all", h.CheckAllProxies)
		api.GET("/proxies/check-all/status", h.CheckAllStatus)
		api.GET("/proxy/:id", h.GetProxy)
		api.GET("/proxy/random", h.GetRandomProxy)
		api.POST("/proxy", h.AddProxy)
		api.DELETE("/proxy/:id", h.DeleteProxy)
		api.POST("/proxy/:id/check", h.CheckProxy)

		api.GET("/subs", h.GetSubscribes)
		api.POST("/subs", h.AddSubscribe)
		api.DELETE("/subs/:id", h.DeleteSubscribe)
		api.POST("/subs/:id/refresh", h.RefreshSubscribe)
		api.POST("/subs/refresh-all", h.RefreshAllSubscribes)

		api.GET("/export", h.Export)
		api.GET("/export/clash", h.ExportClash)
		api.GET("/export/surge", h.ExportSurge)
		api.GET("/export/proxy", h.ExportProxy)

		api.GET("/stats", h.GetStats)
	}

	r.GET("/", h.Index)
}

func (h *Handler) CheckAllProxies(c *gin.Context) {
	concurrency := 5
	if q := c.Query("concurrency"); q != "" {
		if v, err := strconv.Atoi(q); err == nil {
			concurrency = v
		}
	}
	st, err := h.checker.StartCheckAll(concurrency)
	if err != nil {
		c.JSON(409, st)
		return
	}
	c.JSON(200, st)
}

func (h *Handler) CheckAllStatus(c *gin.Context) {
	st := h.checker.GetCheckAllStatus()
	c.JSON(200, st)
}

func (h *Handler) Index(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Content-Type", "text/html")
	c.File("./web/index.html")
}

func (h *Handler) GetProxies(c *gin.Context) {
	filter := parseFilter(c)
	proxies, err := h.storage.GetProxiesByFilter(filter)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"proxies": proxies})
}

func (h *Handler) GetProxy(c *gin.Context) {
	id := c.Param("id")
	proxy, err := h.storage.GetProxy(id)
	if err != nil {
		c.JSON(404, gin.H{"error": "proxy not found"})
		return
	}
	c.JSON(200, proxy)
}

func (h *Handler) GetRandomProxy(c *gin.Context) {
	filter := parseFilter(c)
	proxy, err := h.storage.GetRandomProxy(filter)
	if err != nil {
		c.JSON(404, gin.H{"error": "no proxy available"})
		return
	}
	c.JSON(200, proxy)
}

func (h *Handler) AddProxy(c *gin.Context) {
	var proxy models.Proxy
	if err := c.ShouldBindJSON(&proxy); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	proxy.GenerateID()
	proxy.BuildURL()
	if err := h.storage.AddProxy(&proxy); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, proxy)
}

func (h *Handler) DeleteProxy(c *gin.Context) {
	id := c.Param("id")
	if err := h.storage.DeleteProxy(id); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"message": "deleted"})
}

func (h *Handler) CheckProxy(c *gin.Context) {
	id := c.Param("id")
	
	latency, success, err := h.checker.CheckSingle(id)
	if err != nil {
		c.JSON(404, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(200, gin.H{
		"success": success,
		"latency":  latency,
	})
}

func (h *Handler) GetSubscribes(c *gin.Context) {
	subs, err := h.storage.GetAllSubscribes()
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"subscribes": subs})
}

func (h *Handler) AddSubscribe(c *gin.Context) {
	var sub models.Subscribe
	if err := c.ShouldBindJSON(&sub); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}

	if strings.TrimSpace(sub.URL) == "" {
		c.JSON(400, gin.H{"error": "url is required"})
		return
	}

	if sub.Name == "" {
		sub.Name = "订阅-" + time.Now().Format("20060102150405")
	}

	proxies, subType, err := h.subscriber.FetchSubscription(sub.URL)
	if err != nil {
		c.JSON(500, gin.H{"error": "failed to fetch subscription: " + err.Error()})
		return
	}

	sub.ID = sources.GenerateSubID(sub.URL)
	sub.Type = subType
	sub.ProxyCnt = len(proxies)

	if err := h.storage.AddSubscribe(&sub); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	h.storage.AddProxies(proxies)

	c.JSON(200, sub)
}

func (h *Handler) DeleteSubscribe(c *gin.Context) {
	id := c.Param("id")
	if err := h.storage.DeleteSubscribe(id); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"message": "deleted"})
}

func (h *Handler) RefreshSubscribe(c *gin.Context) {
	id := c.Param("id")
	sub, err := h.storage.GetSubscribe(id)
	if err != nil {
		c.JSON(404, gin.H{"error": "subscribe not found"})
		return
	}

	proxies, _, err := h.subscriber.FetchSubscription(sub.URL)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	sub.ProxyCnt = len(proxies)
	sub.LastFetch = sub.UpdatedAt
	h.storage.UpdateSubscribe(sub)
	h.storage.AddProxies(proxies)

	c.JSON(200, sub)
}

func (h *Handler) RefreshAllSubscribes(c *gin.Context) {
	subs, err := h.storage.GetAllSubscribes()
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	var cfgSubs []config.SubscribeConfig
	for _, s := range subs {
		cfgSubs = append(cfgSubs, config.SubscribeConfig{
			Name:    s.Name,
			URL:     s.URL,
			Enabled: s.Enable,
		})
	}

	proxies, err := h.subscriber.FetchAllSubscriptions(cfgSubs)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	h.storage.AddProxies(proxies)

	c.JSON(200, gin.H{"message": "refreshed", "count": len(proxies)})
}

func (h *Handler) Export(c *gin.Context) {
	if !h.validateToken(c) {
		return
	}

	opts := parseExportOptions(c)
	content, err := h.exporter.ExportWithGateway(opts, h.gatewayHintFromRequest(c))
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.String(200, content)
}

func (h *Handler) ExportClash(c *gin.Context) {
	if !h.validateToken(c) {
		return
	}

	opts := parseExportOptions(c)
	opts.Format = "clash"
	content, err := h.exporter.ExportWithGateway(opts, h.gatewayHintFromRequest(c))
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.String(200, content)
}

func (h *Handler) ExportSurge(c *gin.Context) {
	if !h.validateToken(c) {
		return
	}

	opts := parseExportOptions(c)
	opts.Format = "surge"
	content, err := h.exporter.ExportWithGateway(opts, exporter.GatewayHint{})
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.String(200, content)
}

func (h *Handler) ExportProxy(c *gin.Context) {
	if !h.validateToken(c) {
		return
	}

	opts := parseExportOptions(c)
	opts.Format = "proxy"
	content, err := h.exporter.ExportWithGateway(opts, exporter.GatewayHint{})
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.String(200, content)
}


func (h *Handler) gatewayHintFromRequest(c *gin.Context) exporter.GatewayHint {
	if !h.cfg.Gateway.Enabled {
		return exporter.GatewayHint{}
	}
	host := strings.TrimSpace(h.cfg.Gateway.PublicHost)
	if host == "" {
		// Derive host from the request, so the same server can serve:
		// - local subscription URL (localhost) -> gateway server=localhost
		// - LAN IP subscription URL -> gateway server=<LAN IP>
		// - domain subscription URL -> gateway server=<domain>
		rh := strings.TrimSpace(c.GetHeader("X-Forwarded-Host"))
		if rh != "" {
			// May contain multiple values.
			if idx := strings.Index(rh, ","); idx != -1 {
				rh = strings.TrimSpace(rh[:idx])
			}
		}
		if rh == "" {
			rh = strings.TrimSpace(c.Request.Host)
		}
		if rh != "" {
			if h, _, err := net.SplitHostPort(rh); err == nil {
				host = h
			} else {
				host = rh
			}
		}
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	name := "Auto - ProxyPool Gateway"
	return exporter.GatewayHint{
		Enabled: true,
		Host:    host,
		Port:    h.cfg.Gateway.Socks5Port,
		Name:    name,
		User:    h.cfg.Gateway.Username,
		Pass:    h.cfg.Gateway.Password,
	}
}

func (h *Handler) GetStats(c *gin.Context) {
	stats, err := h.storage.GetStats()
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, stats)
}

func (h *Handler) validateToken(c *gin.Context) bool {
	token := c.Query("token")
	if token == "" {
		return true
	}

	hash := sha256.Sum256([]byte(token + h.cfg.Server.Secret))
	expected := hex.EncodeToString(hash[:])

	if token != expected {
		c.JSON(403, gin.H{"error": "invalid token"})
		return false
	}
	return true
}

func parseFilter(c *gin.Context) storage.ProxyFilter {
	filter := storage.ProxyFilter{}

	if protocols := c.Query("protocols"); protocols != "" {
		filter.Protocols = strings.Split(protocols, ",")
	}

	if scoreMin := c.Query("score_min"); scoreMin != "" {
		if v, err := strconv.ParseFloat(scoreMin, 64); err == nil {
			filter.ScoreMin = v
		}
	}

	if limit := c.Query("limit"); limit != "" {
		if v, err := strconv.Atoi(limit); err == nil {
			filter.Limit = v
		}
	}

	if country := c.Query("country"); country != "" {
		filter.Country = country
	}

	return filter
}

func parseExportOptions(c *gin.Context) exporter.ExportOptions {
	opts := exporter.ExportOptions{
		Format: c.DefaultQuery("format", "proxy"),
	}

	if protocols := c.Query("protocols"); protocols != "" {
		opts.Protocols = strings.Split(protocols, ",")
	}

	if scoreMin := c.Query("score_min"); scoreMin != "" {
		if v, err := strconv.ParseFloat(scoreMin, 64); err == nil {
			opts.ScoreMin = v
		}
	}

	if limit := c.Query("limit"); limit != "" {
		if v, err := strconv.Atoi(limit); err == nil {
			opts.Limit = v
		}
	}

	if country := c.Query("country"); country != "" {
		opts.Country = country
	}

	opts.Token = c.Query("token")

	return opts
}
