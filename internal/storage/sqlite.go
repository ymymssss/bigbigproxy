package storage

import (
	"crypto/md5"
	"fmt"
	"strings"
	"os"
	"path/filepath"
	"sync"
	"time"

	"proxy-pool/internal/config"
	"proxy-pool/internal/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	db   *gorm.DB
	lock sync.RWMutex
)

type Storage struct{}

func Init(cfg *config.DatabaseConfig) error {
	dir := filepath.Dir(cfg.Path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create data dir: %w", err)
	}

	var err error
	db, err = gorm.Open(sqlite.Open(cfg.Path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}

	if err := db.AutoMigrate(&models.Proxy{}, &models.Subscribe{}); err != nil {
		return fmt.Errorf("failed to migrate database: %w", err)
	}

	return nil
}

func GetDB() *gorm.DB {
	lock.RLock()
	defer lock.RUnlock()
	return db
}

func NewStorage() *Storage {
	return &Storage{}
}

func (s *Storage) AddProxy(proxy *models.Proxy) error {
    // Ensure the proxy has a unique display name across the pool
    baseName := proxy.Name
    if strings.TrimSpace(baseName) == "" {
        baseName = fmt.Sprintf("%s-%s:%d", proxy.Protocol, proxy.Host, proxy.Port)
    }
    name := baseName
    for i := 1; ; i++ {
        var existing models.Proxy
        if err := GetDB().Where("name = ?", name).First(&existing).Error; err != nil {
            // not found -> unique
            break
        }
        name = fmt.Sprintf("%s-%d", baseName, i)
    }
    proxy.Name = name

    proxy.GenerateID()
	if proxy.CreatedAt.IsZero() {
		proxy.CreatedAt = time.Now()
	}
	proxy.UpdatedAt = time.Now()

	var existing models.Proxy
	if err := GetDB().Where("id = ?", proxy.ID).First(&existing).Error; err == nil {
		if proxy.Score > existing.Score {
			return GetDB().Model(&existing).Updates(map[string]interface{}{
				"latency":      proxy.Latency,
				"success_cnt":  proxy.SuccessCnt,
				"fail_cnt":     proxy.FailCnt,
				"success_rate": proxy.SuccessRate,
				"stability":    proxy.Stability,
				"score":        proxy.Score,
				"extra":        firstNonEmpty(proxy.Extra, existing.Extra),
				"updated_at":   time.Now(),
			}).Error
		}
		return nil
	}

	return GetDB().Create(proxy).Error
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Storage) AddProxies(proxies []*models.Proxy) error {
	for _, p := range proxies {
		if err := s.AddProxy(p); err != nil {
			continue
		}
	}
	return nil
}

func (s *Storage) GetProxy(id string) (*models.Proxy, error) {
	var proxy models.Proxy
	if err := GetDB().Where("id = ?", id).First(&proxy).Error; err != nil {
		return nil, err
	}
	return &proxy, nil
}

func (s *Storage) GetAllProxies() ([]*models.Proxy, error) {
	var proxies []*models.Proxy
	if err := GetDB().Where("enable = ?", true).Order("score DESC").Find(&proxies).Error; err != nil {
		return nil, err
	}
	return proxies, nil
}

func (s *Storage) GetProxiesByFilter(filter ProxyFilter) ([]*models.Proxy, error) {
	query := GetDB().Where("enable = ?", true)

	if len(filter.Protocols) > 0 {
		query = query.Where("protocol IN ?", filter.Protocols)
	}
	if filter.ScoreMin > 0 {
		query = query.Where("score >= ?", filter.ScoreMin)
	}
	if filter.Limit > 0 {
		query = query.Limit(filter.Limit)
	}
	if filter.Country != "" {
		query = query.Where("country = ?", filter.Country)
	}

	var proxies []*models.Proxy
	if err := query.Order("score DESC").Find(&proxies).Error; err != nil {
		return nil, err
	}
	return proxies, nil
}

func (s *Storage) GetRandomProxy(filter ProxyFilter) (*models.Proxy, error) {
	proxies, err := s.GetProxiesByFilter(filter)
	if err != nil || len(proxies) == 0 {
		return nil, err
	}
	
	idx := time.Now().UnixNano() % int64(len(proxies))
	return proxies[idx], nil
}

func (s *Storage) UpdateProxy(proxy *models.Proxy) error {
	proxy.UpdatedAt = time.Now()
	return GetDB().Save(proxy).Error
}

func (s *Storage) UpdateProxyStats(id string, latency int64, success bool) error {
	var proxy models.Proxy
	if err := GetDB().Where("id = ?", id).First(&proxy).Error; err != nil {
		return err
	}

	proxy.LastCheckAt = time.Now()
	proxy.Latency = latency

	if success {
		proxy.SuccessCnt++
	} else {
		proxy.FailCnt++
	}

	total := proxy.SuccessCnt + proxy.FailCnt
	proxy.SuccessRate = float64(proxy.SuccessCnt) / float64(total)

	return GetDB().Save(&proxy).Error
}

func (s *Storage) DeleteProxy(id string) error {
	return GetDB().Where("id = ?", id).Delete(&models.Proxy{}).Error
}

func (s *Storage) DeleteAllProxies() error {
	return GetDB().Where("1=1").Delete(&models.Proxy{}).Error
}

func (s *Storage) GetStats() (Stats, error) {
	var stats Stats
	var protocolStats []ProtocolStat

	GetDB().Model(&models.Proxy{}).Count(&stats.Total)
	GetDB().Model(&models.Proxy{}).Where("score > 0").Count(&stats.Active)

	var results []struct {
		Protocol string
		Count    int
	}
	GetDB().Model(&models.Proxy{}).Select("protocol, count(*) as count").Group("protocol").Scan(&results)

	for _, r := range results {
		protocolStats = append(protocolStats, ProtocolStat{
			Protocol: r.Protocol,
			Count:    r.Count,
		})
	}
	stats.Protocols = protocolStats

	return stats, nil
}

type ProxyFilter struct {
	Protocols []string
	ScoreMin  float64
	Limit     int
	Country   string
}

type Stats struct {
	Total     int64           `json:"total"`
	Active    int64           `json:"active"`
	Protocols []ProtocolStat  `json:"protocols"`
}

type ProtocolStat struct {
	Protocol string `json:"protocol"`
	Count    int    `json:"count"`
}

func (s *Storage) AddSubscribe(sub *models.Subscribe) error {
	if sub.ID == "" {
		sub.ID = fmt.Sprintf("%x", md5.Sum([]byte(sub.URL)))
	}
	sub.CreatedAt = time.Now()
	sub.UpdatedAt = time.Now()
	return GetDB().Create(sub).Error
}

func (s *Storage) GetAllSubscribes() ([]*models.Subscribe, error) {
	var subs []*models.Subscribe
	if err := GetDB().Order("created_at DESC").Find(&subs).Error; err != nil {
		return nil, err
	}
	return subs, nil
}

func (s *Storage) GetSubscribe(id string) (*models.Subscribe, error) {
	var sub models.Subscribe
	if err := GetDB().Where("id = ?", id).First(&sub).Error; err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *Storage) UpdateSubscribe(sub *models.Subscribe) error {
	sub.UpdatedAt = time.Now()
	return GetDB().Save(sub).Error
}

func (s *Storage) DeleteSubscribe(id string) error {
	return GetDB().Where("id = ?", id).Delete(&models.Subscribe{}).Error
}
