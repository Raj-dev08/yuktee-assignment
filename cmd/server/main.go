package main

import (
	"context"
	"fmt"
	"log"
	"net/http"

	"github.com/joho/godotenv"

	"github.com/Raj-dev08/yuktee-assignment/internal/config"
	"github.com/Raj-dev08/yuktee-assignment/internal/lib"
	"github.com/Raj-dev08/yuktee-assignment/internal/services"
)

func main() {
	_ = godotenv.Load()

	ctx := context.Background()

	cfg := config.Load()

	// PostgreSQL
	db, err := lib.NewPostgres(ctx, cfg.PostgresURL)
	if err != nil {
		log.Fatal("failed to connect to postgres:", err)
	}
	defer db.Close()

	// Redis
	redisClient := lib.NewRedis(cfg.RedisAddr)
	defer redisClient.Close()

	if err := lib.PingRedis(ctx, redisClient); err != nil {
		log.Fatal("failed to connect to redis:", err)
	}

	// Redis lock service
	redisLock := lib.NewRedisLock(redisClient)

	// Lead service
	leadController := services.NewLeadController(
		db,
		redisLock,
	)

	notifyController := services.NewNotifyController(
		db,
	)

	mux := http.NewServeMux()

	mux.HandleFunc(
		"POST /leads/{id}/claim",
		leadController.Claim,
	)

	mux.HandleFunc(
		"POST /leads/{id}/release",
		leadController.Release,
	)

	mux.HandleFunc(
		"POST /leads/{id}/notify",
		notifyController.Notify,
	)

	addr := ":" + cfg.Port

	fmt.Printf("Server running on %s\n", addr)

	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
