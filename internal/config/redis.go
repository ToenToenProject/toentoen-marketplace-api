package config

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"

	"github.com/redis/go-redis/v9"
)

var RDB *redis.Client
var Ctx = context.Background()

func ConnectRedis() {
	redisHost := os.Getenv("REDIS_HOST")
	redisPort := os.Getenv("REDIS_PORT")

	// Local development fallback defaults.
	if redisHost == "" {
		redisHost = "127.0.0.1"
	}
	if redisPort == "" {
		redisPort = "6379"
	}

	redisDB := 0
	if rawDB := os.Getenv("REDIS_DB"); rawDB != "" {
		if parsed, err := strconv.Atoi(rawDB); err == nil && parsed >= 0 {
			redisDB = parsed
		} else {
			log.Printf("⚠️ Invalid REDIS_DB %q, falling back to 0", rawDB)
		}
	}

	addr := fmt.Sprintf("%s:%s", redisHost, redisPort)

	RDB = redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: os.Getenv("REDIS_PASSWORD"),
		DB:       redisDB,
	})

	if err := RDB.Ping(Ctx).Err(); err != nil {
		log.Fatalf("Gagal terhubung ke Redis di %s (DB %d): %v", addr, redisDB, err)
	}
	log.Printf("🚀 Berhasil terhubung ke Redis (DB %d)!", redisDB)
}