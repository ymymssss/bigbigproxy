package config

import (
	"fmt"
	"time"

	"github.com/spf13/viper"
)

type Config struct {
	Server     ServerConfig     `mapstructure:"server"`
	Gateway    GatewayConfig    `mapstructure:"gateway"`
	Database   DatabaseConfig   `mapstructure:"database"`
	Checker    CheckerConfig    `mapstructure:"checker"`
	Scorer     ScorerConfig     `mapstructure:"scorer"`
	Importer   ImporterConfig   `mapstructure:"importer"`
	Subscribes []SubscribeConfig `mapstructure:"subscribes"`
	FreeProxies FreeProxiesConfig `mapstructure:"free_proxies"`
}

type GatewayConfig struct {
	Enabled        bool          `mapstructure:"enabled"`
	ListenHost     string        `mapstructure:"listen_host"`
	Socks5Port     int           `mapstructure:"socks5_port"`
	PublicHost     string        `mapstructure:"public_host"`
	Username       string        `mapstructure:"username"`
	Password       string        `mapstructure:"password"`
	Mode           string        `mapstructure:"mode"` // best | rotate | per_request
	RotateInterval time.Duration `mapstructure:"rotate_interval"`
}

func (g *GatewayConfig) Socks5ListenAddr() string {
	return fmt.Sprintf("%s:%d", g.ListenHost, g.Socks5Port)
}

type ServerConfig struct {
	Host    string `mapstructure:"host"`
	Port    int    `mapstructure:"port"`
	Secret  string `mapstructure:"secret"`
}

type DatabaseConfig struct {
	Path string `mapstructure:"path"`
}

type CheckerConfig struct {
	TargetURL   string        `mapstructure:"target_url"`
	Timeout     int           `mapstructure:"timeout"`
	Concurrency int           `mapstructure:"concurrency"`
	Interval    int           `mapstructure:"interval"`
	DeleteAfterFailures int   `mapstructure:"delete_after_failures"`
}

type ScorerConfig struct {
	LatencyWeight    float64 `mapstructure:"latency_weight"`
	SuccessRateWeight float64 `mapstructure:"success_rate_weight"`
	StabilityWeight  float64 `mapstructure:"stability_weight"`
	MaxLatency       int64   `mapstructure:"max_latency"`
}

type ImporterConfig struct {
	Concurrency      int           `mapstructure:"concurrency"`
	RefreshInterval  time.Duration `mapstructure:"refresh_interval"`
}

type SubscribeConfig struct {
	Name    string `mapstructure:"name"`
	URL     string `mapstructure:"url"`
	Enabled bool   `mapstructure:"enabled"`
}

type FreeProxiesConfig struct {
	Enabled bool     `mapstructure:"enabled"`
	Sources []string `mapstructure:"sources"`
}

func (s *ServerConfig) Address() string {
	return fmt.Sprintf("%s:%d", s.Host, s.Port)
}

var cfg *Config

func Load(configPath string) (*Config, error) {
	viper.SetConfigFile(configPath)
	viper.SetConfigType("yaml")

	if err := viper.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	cfg = &Config{}
	if err := viper.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return cfg, nil
}

func Get() *Config {
	return cfg
}
