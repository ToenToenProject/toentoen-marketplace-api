package meilisearch

import (
	"log"
	"os"
	"strings"

	"toentoen-backend/internal/config"

	"github.com/meilisearch/meilisearch-go"
)

var Client meilisearch.ServiceManager

// IndexPrefix returns the optional environment prefix for Meilisearch indexes (e.g. "dev_", "prod_").
func IndexPrefix() string {
	return strings.TrimSpace(os.Getenv("MEILI_INDEX_PREFIX"))
}

// BusinessesIndexName returns the environment-scoped Meilisearch businesses index name.
func BusinessesIndexName() string {
	return IndexPrefix() + "businesses"
}

// ProductsIndexName returns the environment-scoped Meilisearch products index name.
func ProductsIndexName() string {
	return IndexPrefix() + "products"
}

func ConnectMeilisearch() {
	Client = meilisearch.New(config.Envs.MeiliHost, meilisearch.WithAPIKey(config.Envs.MeiliMasterKey))

	health, err := Client.Health()
	if err != nil {
		log.Printf("⚠️  Meilisearch connection error: %v", err)
	} else {
		log.Printf("🔍 Connected to Meilisearch (%s, prefix=%q)", health.Status, IndexPrefix())
	}
}
