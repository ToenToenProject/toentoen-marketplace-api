package main

import (
	"log"
	"toentoen-backend/internal/config"
	"toentoen-backend/internal/domain/meta"
	"toentoen-backend/pkg/database"
	"toentoen-backend/pkg/meilisearch"

	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load(); err != nil {
		log.Println("Warning: .env file not found, using system env")
	}

	config.InitConfig()
	database.ConnectDB()
	config.ConnectRedis()
	meilisearch.ConnectMeilisearch()
	db := database.DB

	log.Println("Starting idempotent slug-based Category & Tag seeding + legacy migration...")

	report, err := meta.SeedMasterCategoriesAndTags(db, true)
	if err != nil {
		log.Fatalf("Failed seeding categories & tags: %v", err)
	}

	if err := meta.SeedIndonesiaRegions(db); err != nil {
		log.Printf("⚠️ Failed seeding Indonesia regions: %v", err)
	}

	log.Printf(
		"Seeding completed: %d categories, %d tag groups, %d canonical tags. Impacted businesses: %d, migrated tag links: %d, legacy tags moved to Highlights: %d.",
		report.CategoriesCount,
		report.GroupsCount,
		report.CanonicalTagsCount,
		report.ImpactedBusinessCount,
		report.MigratedTagLinksCount,
		report.LegacyTagsMovedToGroup,
	)
}
