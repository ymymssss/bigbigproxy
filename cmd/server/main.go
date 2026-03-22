package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"proxy-pool/internal/config"
	"proxy-pool/internal/handler"
	"proxy-pool/internal/sources"
	"proxy-pool/internal/storage"
)

func main() {
	configPath := flag.String("c", "config.yaml", "path to config yaml")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	if err := storage.Init(&cfg.Database); err != nil {
		log.Fatalf("Failed to init storage: %v", err)
	}

	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()

	h := handler.NewHandler(cfg)
	h.RegisterRoutes(r)

	go func() {
		log.Printf("Server starting on %s", cfg.Server.Address())
		if err := r.Run(cfg.Server.Address()); err != nil {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	go startBackgroundTasks(cfg)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")
}

func startBackgroundTasks(cfg *config.Config) {
	subscriber := sources.NewSubscriber(&cfg.Importer)

	if len(cfg.Subscribes) > 0 {
		log.Println("Importing initial subscriptions...")
		proxies, err := subscriber.FetchAllSubscriptions(cfg.Subscribes)
		if err != nil {
			log.Printf("Failed to fetch subscriptions: %v", err)
		} else {
			storage.NewStorage().AddProxies(proxies)
			log.Printf("Imported %d proxies from subscriptions", len(proxies))
		}
	}

	ticker := time.NewTicker(cfg.Importer.RefreshInterval)
	go func() {
		for range ticker.C {
			log.Println("Refreshing subscriptions...")
			subs, _ := storage.NewStorage().GetAllSubscribes()
			var cfgSubs []config.SubscribeConfig
			for _, s := range subs {
				cfgSubs = append(cfgSubs, config.SubscribeConfig{
					Name:    s.Name,
					URL:     s.URL,
					Enabled: s.Enable,
				})
			}
			proxies, err := subscriber.FetchAllSubscriptions(cfgSubs)
			if err != nil {
				log.Printf("Failed to refresh subscriptions: %v", err)
			} else {
				storage.NewStorage().AddProxies(proxies)
				log.Printf("Refreshed %d proxies", len(proxies))
			}
		}
	}()
}
