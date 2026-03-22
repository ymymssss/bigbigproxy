package scorer

import (
	"math"
	"sync"

	"proxy-pool/internal/config"
	"proxy-pool/internal/models"
	"proxy-pool/internal/storage"
)

type Scorer struct {
	cfg     *config.ScorerConfig
	storage *storage.Storage
	mu      sync.RWMutex
}

func NewScorer(cfg *config.ScorerConfig) *Scorer {
	return &Scorer{
		cfg:     cfg,
		storage: storage.NewStorage(),
	}
}

func (s *Scorer) CalculateScore(proxy *models.Proxy) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	latencyScore := 1.0
	if s.cfg.MaxLatency > 0 && proxy.Latency > 0 {
		latencyScore = 1.0 - float64(proxy.Latency)/float64(s.cfg.MaxLatency)
		if latencyScore < 0 {
			latencyScore = 0
		}
	}

	successScore := proxy.SuccessRate

	stabilityScore := s.calculateStability(proxy)

	// Give new proxies a neutral starting point so list ordering is meaningful
	// even before enough history is accumulated.
	if proxy.SuccessCnt+proxy.FailCnt == 0 {
		successScore = 0.5
		stabilityScore = 0.5
	}

	score := s.cfg.LatencyWeight*latencyScore +
		s.cfg.SuccessRateWeight*successScore +
		s.cfg.StabilityWeight*stabilityScore

	return math.Round(score*100) / 100
}

func (s *Scorer) calculateStability(proxy *models.Proxy) float64 {
	total := proxy.SuccessCnt + proxy.FailCnt
	if total < 5 {
		return 0.5
	}

	avgLatency := float64(proxy.Latency)
	if avgLatency == 0 {
		return 1.0
	}

	variance := 0.1
	coefficient := 1.0 - variance
	if coefficient < 0 {
		coefficient = 0
	}

	return coefficient
}

func (s *Scorer) UpdateScore(id string) error {
	proxy, err := s.storage.GetProxy(id)
	if err != nil {
		return err
	}

	proxy.Score = s.CalculateScore(proxy)
	return s.storage.UpdateProxy(proxy)
}

func (s *Scorer) RecalculateAllScores() error {
	proxies, err := s.storage.GetAllProxies()
	if err != nil {
		return err
	}

	for _, p := range proxies {
		p.Score = s.CalculateScore(p)
		s.storage.UpdateProxy(p)
	}

	return nil
}
