package promotion

import (
	"log"
	"time"

	"toentoen-backend/internal/domain/notification"
	"toentoen-backend/internal/domain/realtime"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/database"
	"toentoen-backend/pkg/meilisearch"
	"toentoen-backend/pkg/utils"

	"gorm.io/gorm"
)

// StartPromotionWorker runs a 1-minute background scheduler to:
func StartPromotionWorker(db *gorm.DB, notifService notification.NotificationService, hubs ...*realtime.Hub) {
	if db == nil {
		return
	}

	var wsHub *realtime.Hub
	if len(hubs) > 0 {
		wsHub = hubs[0]
	}

	repo := NewPromotionRepository(db)

	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()

		for range ticker.C {
			now := time.Now()
			processScheduledPromotions(db, repo, notifService, wsHub, now)
			processExpiredPromotions(db, repo, wsHub, now)
			processExpiredPromotionalPosts(db, now)
		}
	}()
}

func processScheduledPromotions(
	db *gorm.DB,
	repo PromotionRepository,
	notifService notification.NotificationService,
	wsHub *realtime.Hub,
	now time.Time,
) {
	promos, err := repo.GetScheduledPromotionsToActivate(now)
	if err != nil || len(promos) == 0 {
		return
	}

	for _, promo := range promos {
		pCopy := promo
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&models.Promotion{}).
				Where("promotion_id = ? AND status = ?", pCopy.PromotionID, models.PromotionStatusScheduled).
				Updates(map[string]interface{}{
					"status":      models.PromotionStatusActive,
					"notified_at": now,
					"updated_at":  now,
				}).Error; err != nil {
				return err
			}

			img := ""
			if pCopy.PromotionType == models.PromotionTypeBundling {
				if pCopy.PackageImage != nil && *pCopy.PackageImage != "" {
					img = *pCopy.PackageImage
				} else if len(pCopy.BundleItems) > 0 && pCopy.BundleItems[0].Product != nil && len(pCopy.BundleItems[0].Product.ProductPreview) > 0 {
					img = pCopy.BundleItems[0].Product.ProductPreview[0]
				}
			} else {
				if pCopy.MainProduct != nil && len(pCopy.MainProduct.ProductPreview) > 0 {
					img = pCopy.MainProduct.ProductPreview[0]
				}
			}
			images := []string{}
			if img != "" {
				images = append(images, img)
			}

			autoPost := models.BusinessPost{
				PostID:         utils.GenerateUUID("POST"),
				BusinessID:     pCopy.BusinessID,
				Content:        pCopy.Caption,
				Images:         images,
				IsPromotion:    true,
				PromotionID:    &pCopy.PromotionID,
				PromotionEndAt: &pCopy.EndAt,
				LikeCount:      0,
				CommentCount:   0,
				CreatedAt:      now,
				UpdatedAt:      now,
			}
			if err := tx.Create(&autoPost).Error; err != nil {
				return err
			}

			if err := tx.Model(&models.Promotion{}).
				Where("promotion_id = ?", pCopy.PromotionID).
				Update("post_id", autoPost.PostID).Error; err != nil {
				return err
			}

			if pCopy.PromotionType != models.PromotionTypeBundling {
				for _, pp := range pCopy.Products {
					if err := tx.Model(&models.Product{}).
						Where("product_id = ? AND business_id = ?", pp.ProductID, pCopy.BusinessID).
						Updates(map[string]interface{}{
							"discount_type":     pp.DiscountType,
							"discount":          pp.Discount,
							"max_discount":      pp.MaxDiscount,
							"discount_start_at": &pCopy.StartAt,
							"discount_end_at":   &pCopy.EndAt,
							"updated_at":        now,
						}).Error; err != nil {
						return err
					}
				}
			}

			return nil
		})

		if err != nil {
			log.Printf("⚠️ [PROMOTION-WORKER] Gagal mengaktifkan promosi %s: %v", pCopy.PromotionID, err)
			continue
		}

		log.Printf("🎉 [PROMOTION-WORKER] Berhasil mengaktifkan promosi %s untuk bisnis %s", pCopy.PromotionID, pCopy.BusinessID)

		if notifService != nil {
			productIDs := make([]string, 0)
			var mainProd *models.Product
			if pCopy.PromotionType == models.PromotionTypeBundling {
				for _, bi := range pCopy.BundleItems {
					productIDs = append(productIDs, bi.ProductID)
				}
				if len(pCopy.BundleItems) > 0 {
					mainProd = pCopy.BundleItems[0].Product
				}
			} else {
				for _, pp := range pCopy.Products {
					productIDs = append(productIDs, pp.ProductID)
				}
				mainProd = pCopy.MainProduct
			}
			notification.NotifyPromotionCreated(database.DB, notifService, pCopy.BusinessID, &pCopy, mainProd, productIDs, pCopy.CreatedBy)
		}
		go meilisearch.SyncBusiness(database.DB, pCopy.BusinessID)
		go meilisearch.SyncPromotion(database.DB, pCopy.PromotionID)
		if wsHub != nil {
			go realtime.BroadcastToBusinessTeam(db, wsHub, pCopy.BusinessID, realtime.WSEvent{
				Type: "promotion_updated",
				Data: map[string]interface{}{
					"business_id":  pCopy.BusinessID,
					"promotion_id": pCopy.PromotionID,
					"status":       "active",
					"updated_at":   now,
				},
			})
		}
	}
}

func processExpiredPromotions(db *gorm.DB, repo PromotionRepository, wsHub *realtime.Hub, now time.Time) {
	promos, err := repo.GetActivePromotionsToExpire(now)
	if err != nil || len(promos) == 0 {
		return
	}

	for _, promo := range promos {
		pCopy := promo
		if err := repo.ExpirePromotionAndRestoreDiscounts(&pCopy); err != nil {
			log.Printf("⚠️ [PROMOTION-WORKER] Gagal menyelesaikan promosi %s: %v", pCopy.PromotionID, err)
			continue
		}
		log.Printf("⏱️ [PROMOTION-WORKER] Promosi %s telah berakhir secara otomatis", pCopy.PromotionID)
		go meilisearch.SyncBusiness(database.DB, pCopy.BusinessID)
		go meilisearch.SyncPromotion(database.DB, pCopy.PromotionID)
		if wsHub != nil {
			go realtime.BroadcastToBusinessTeam(db, wsHub, pCopy.BusinessID, realtime.WSEvent{
				Type: "promotion_updated",
				Data: map[string]interface{}{
					"business_id":  pCopy.BusinessID,
					"promotion_id": pCopy.PromotionID,
					"status":       "expired",
					"updated_at":   now,
				},
			})
		}
	}
}

var hasPromotionEndAtColumn bool

func processExpiredPromotionalPosts(db *gorm.DB, now time.Time) {
	if !hasPromotionEndAtColumn {
		if db.Migrator().HasTable(&models.BusinessPost{}) && db.Migrator().HasColumn(&models.BusinessPost{}, "promotion_end_at") {
			hasPromotionEndAtColumn = true
		} else {
			// Attempt column creation if missing.
			if err := db.Exec("ALTER TABLE business_posts ADD COLUMN IF NOT EXISTS promotion_end_at TIMESTAMPTZ").Error; err == nil {
				hasPromotionEndAtColumn = true
			} else {
				// Defer if column does not yet exist.
				return
			}
		}
	}

	err := db.Model(&models.BusinessPost{}).
		Where("is_promotion = true AND promotion_end_at IS NOT NULL AND promotion_end_at <= ?", now).
		Updates(map[string]interface{}{
			"is_promotion": false,
			"updated_at":   now,
		}).Error
	if err != nil {
		log.Printf("⚠️ [PROMOTION-WORKER] Gagal menghentikan postingan promosi yang expired: %v", err)
	}
}
