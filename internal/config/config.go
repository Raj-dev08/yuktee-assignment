package config

import "os"

type Config struct {
	PostgresURL string
	RedisAddr   string
	Port        string
}

func Load() Config {
	return Config{
		PostgresURL: getEnv(
			"DATABASE_URL",
			"postgres://yuktee:yuktee@localhost:5432/yuktee?sslmode=disable",
		),
		RedisAddr: getEnv("REDIS_ADDR", "localhost:6379"),
		Port:      getEnv("PORT", "8080"),
	}
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)

	if value == "" {
		return fallback
	}

	return value
}
