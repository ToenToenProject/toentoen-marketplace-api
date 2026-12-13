package meta

import (
	"log"
	"strings"

	"toentoen-backend/internal/config"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/meilisearch"

	"gorm.io/gorm"
)

type TagSeedSpec struct {
	Slug     string
	Name     string
	LabelID  string
	LabelEN  string
	Group    string
	Children []TagSeedSpec
}

type GroupSeedSpec struct {
	Slug    string
	Name    string
	LabelID string
	LabelEN string
	TagType string
}

type CategoryRuleSpec struct {
	Slug     string
	Name     string
	TagSlugs []string
}

type TagSeedReport struct {
	CategoriesCount        int
	GroupsCount            int
	CanonicalTagsCount     int
	ImpactedBusinessCount  int64
	MigratedTagLinksCount  int64
	LegacyTagsMovedToGroup int64
}

var legacyTagMappings = map[string][]string{
	"tersedia wi-fi":                  {"wifi-available"},
	"tersedia wifi":                   {"wifi-available"},
	"wifi":                            {"wifi-available"},
	"area merokok":                    {"indoor-smoking-area", "outdoor-smoking-area"},
	"bebas asap rokok":                {"env-non-smoking"},
	"ramah hewan peliharaan":          {"pet-friendly"},
	"tempat duduk luar ruangan":       {"outdoor-seating"},
	"tempat duduk dalam ruangan":      {"indoor-seating"},
	"work-friendly (laptop-friendly)": {"work-friendly"},
	"ramah keluarga":                  {"family-friendly"},
	"ramah anak":                      {"kids-friendly"},
	"akses kursi roda":                {"wheelchair-accessible"},
	"parkir tersedia":                 {"parking-available"},
	"parkir motor":                    {"motorcycle-parking"},
	"parkir sepeda":                   {"bicycle-parking"},
	"musholla":                        {"prayer-room-musholla"},
	"tempat ibadah":                   {"prayer-room-musholla"},
	"tunai":                           {"cash"},
	"kartu debit":                     {"debit-card"},
	"kartu kredit":                    {"credit-card"},
	"halal":                           {"halal-certified"},
	"ber-ac":                          {"air-conditioned"},
	"tempat tenang":                   {"quiet-place"},
}

// SeedMasterCategoriesAndTags performs idempotent upsert of the 21 categories, 9 canonical tag groups,
// deduplicated master tags (with key, label_id, label_en), category_tag_rules, legacy business tag migration,
// Highlights isolation for non-canonical legacy tags, and Meilisearch bulk re-sync.
func SeedMasterCategoriesAndTags(db *gorm.DB, syncMeili bool) (*TagSeedReport, error) {
	if db == nil {
		return nil, nil
	}

	groups := []GroupSeedSpec{
		{Slug: "accommodation-type", Name: "Accommodation Type", LabelID: "Tipe Akomodasi", LabelEN: "Accommodation Type", TagType: "characteristic"},
		{Slug: "payment-transaction", Name: "Payment & Transaction", LabelID: "Pembayaran & Transaksi", LabelEN: "Payment & Transaction", TagType: "payment"},
		{Slug: "accessibility-facilities", Name: "Accessibility & Facilities", LabelID: "Aksesibilitas & Fasilitas", LabelEN: "Accessibility & Facilities", TagType: "facility"},
		{Slug: "bed-sizes", Name: "Bed Sizes", LabelID: "Ukuran Tempat Tidur", LabelEN: "Bed Sizes", TagType: "facility"},
		{Slug: "room-features", Name: "Room Features", LabelID: "Fitur Kamar", LabelEN: "Room Features", TagType: "facility"},
		{Slug: "service-availability", Name: "Service & Availability", LabelID: "Layanan & Ketersediaan", LabelEN: "Service & Availability", TagType: "service"},
		{Slug: "experience-environment", Name: "Experience & Environment", LabelID: "Pengalaman & Lingkungan", LabelEN: "Experience & Environment", TagType: "characteristic"},
		{Slug: "dietary-special-needs", Name: "Dietary & Special Needs", LabelID: "Diet & Kebutuhan Khusus", LabelEN: "Dietary & Special Needs", TagType: "characteristic"},
		{Slug: "audience-usage", Name: "Audience & Usage", LabelID: "Audiens & Penggunaan", LabelEN: "Audience & Usage", TagType: "characteristic"},
	}

	groupIDMap := make(map[string]int64, len(groups))
	groupTypeMap := make(map[string]string, len(groups))
	for i, g := range groups {
		gid, err := upsertSeedTagGroup(db, g, i+1, true)
		if err != nil {
			return nil, err
		}
		groupIDMap[g.Slug] = gid
		groupTypeMap[g.Slug] = g.TagType
	}

	// Ensure inactive Highlights group exists for legacy/system tags
	highlightsGID, err := upsertSeedTagGroup(db, GroupSeedSpec{
		Slug:    "highlights",
		Name:    "Highlights",
		LabelID: "Sorotan",
		LabelEN: "Highlights",
		TagType: "characteristic",
	}, 99, false)
	if err != nil {
		return nil, err
	}

	tags := canonicalMasterTags()
	tagIDMap := make(map[string]int64, 96)
	for i, t := range tags {
		if err := upsertSeedTag(db, t, groupIDMap[t.Group], groupTypeMap[t.Group], nil, i+1, tagIDMap); err != nil {
			return nil, err
		}
	}

	categories := canonicalCategoryRules()
	activeCatSlugs := make([]string, 0, len(categories))
	activeTagSlugs := make([]string, 0, len(tagIDMap))
	for s := range tagIDMap {
		activeTagSlugs = append(activeTagSlugs, s)
	}

	// Deactivate old rules first, then upsert active rules
	_ = db.Model(&models.CategoryTagRule{}).Where("1 = 1").Update("is_active", false).Error

	for i, c := range categories {
		activeCatSlugs = append(activeCatSlugs, c.Slug)
		catID, err := upsertSeedCategory(db, c.Slug, c.Name, i+1)
		if err != nil {
			return nil, err
		}
		for idx, tSlug := range c.TagSlugs {
			tagID, ok := tagIDMap[tSlug]
			if !ok {
				continue
			}
			rule := models.CategoryTagRule{
				CategoryID: catID,
				TagID:      tagID,
				SortOrder:  idx + 1,
				IsActive:   true,
			}
			if err := db.Where("category_id = ? AND tag_id = ?", catID, tagID).
				Assign(map[string]interface{}{"sort_order": idx + 1, "is_active": true}).
				FirstOrCreate(&rule).Error; err != nil {
				return nil, err
			}
		}
	}

	// Migrate legacy business_has_tags to canonical tag IDs without losing existing business selections
	impactedCount, migratedLinks := migrateLegacyBusinessTags(db, tagIDMap)

	// Soft-deactivate legacy categories & move non-canonical legacy tags to Highlights (is_active = false)
	if len(activeCatSlugs) > 0 {
		_ = db.Model(&models.Category{}).Where("slug IS NULL OR slug NOT IN ?", activeCatSlugs).Update("is_active", false).Error
	}
	var legacyMoved int64
	if len(activeTagSlugs) > 0 {
		res := db.Model(&models.Tag{}).
			Where("slug IS NULL OR slug NOT IN ?", activeTagSlugs).
			Updates(map[string]interface{}{
				"is_active": false,
				"group_id":  highlightsGID,
			})
		legacyMoved = res.RowsAffected
	}

	// Invalidate meta caches in Redis
	if config.RDB != nil {
		if keys, errK := config.RDB.Keys(config.Ctx, "meta:tags:*").Result(); errK == nil && len(keys) > 0 {
			config.RDB.Del(config.Ctx, keys...)
		}
		config.RDB.Del(config.Ctx, "meta:categories:v1")
	}

	if syncMeili && meilisearch.Client != nil {
		if _, errSync := meilisearch.SyncAllBusinesses(db); errSync != nil {
			log.Printf("⚠️ [TAG-SEEDER] Gagal bulk re-sync Meilisearch: %v", errSync)
		}
	}

	return &TagSeedReport{
		CategoriesCount:        len(categories),
		GroupsCount:            len(groups),
		CanonicalTagsCount:     len(tagIDMap),
		ImpactedBusinessCount:  impactedCount,
		MigratedTagLinksCount:  migratedLinks,
		LegacyTagsMovedToGroup: legacyMoved,
	}, nil
}

func migrateLegacyBusinessTags(db *gorm.DB, tagIDMap map[string]int64) (int64, int64) {
	var oldTags []models.Tag
	if err := db.Find(&oldTags).Error; err != nil {
		return 0, 0
	}

	canonicalIDSet := make(map[int64]bool, len(tagIDMap))
	for _, id := range tagIDMap {
		canonicalIDSet[id] = true
	}

	impactedBusinesses := make(map[string]struct{})
	var migratedLinks int64

	for _, oldTag := range oldTags {
		if canonicalIDSet[oldTag.TagID] {
			continue
		}
		// Count businesses referencing any non-canonical tag
		var bizIDs []string
		_ = db.Table("business_has_tags").Where("tag_id = ?", oldTag.TagID).Pluck("business_id", &bizIDs).Error
		for _, bid := range bizIDs {
			impactedBusinesses[bid] = struct{}{}
		}

		targetSlugs, hasMapping := legacyTagMappings[strings.ToLower(strings.TrimSpace(oldTag.Name))]
		if !hasMapping || len(bizIDs) == 0 {
			continue
		}

		for _, targetSlug := range targetSlugs {
			newID, ok := tagIDMap[targetSlug]
			if !ok {
				continue
			}
			for _, bid := range bizIDs {
				res := db.Exec(`INSERT INTO business_has_tags (business_id, tag_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, bid, newID)
				migratedLinks += res.RowsAffected
			}
		}
		// Remove old link only after canonical links are inserted
		_ = db.Exec(`DELETE FROM business_has_tags WHERE tag_id = ?`, oldTag.TagID).Error
	}

	return int64(len(impactedBusinesses)), migratedLinks
}

func upsertSeedCategory(db *gorm.DB, slug, name string, sortOrder int) (int64, error) {
	var cat models.Category
	err := db.Where("slug = ?", slug).First(&cat).Error
	if err != nil {
		errName := db.Where("LOWER(name) = LOWER(?) AND parent_id IS NULL", name).First(&cat).Error
		if errName != nil {
			cat = models.Category{
				Slug:      slug,
				Name:      name,
				SortOrder: sortOrder,
				IsActive:  true,
			}
			if errCreate := db.Create(&cat).Error; errCreate != nil {
				return 0, errCreate
			}
			return cat.CategoryID, nil
		}
	}
	if err := db.Model(&models.Category{}).Where("category_id = ?", cat.CategoryID).Updates(map[string]interface{}{
		"slug":       slug,
		"name":       name,
		"sort_order": sortOrder,
		"is_active":  true,
	}).Error; err != nil {
		return 0, err
	}
	return cat.CategoryID, nil
}

func upsertSeedTagGroup(db *gorm.DB, g GroupSeedSpec, sortOrder int, isActive bool) (int64, error) {
	var grp models.TagGroup
	err := db.Where("slug = ?", g.Slug).First(&grp).Error
	if err != nil {
		grp = models.TagGroup{
			Slug:      g.Slug,
			Name:      g.Name,
			LabelID:   g.LabelID,
			LabelEN:   g.LabelEN,
			TagType:   g.TagType,
			SortOrder: sortOrder,
			IsActive:  isActive,
		}
		if errCreate := db.Create(&grp).Error; errCreate != nil {
			return 0, errCreate
		}
		return grp.GroupID, nil
	}
	if err := db.Model(&models.TagGroup{}).Where("group_id = ?", grp.GroupID).Updates(map[string]interface{}{
		"name":       g.Name,
		"label_id":   g.LabelID,
		"label_en":   g.LabelEN,
		"tag_type":   g.TagType,
		"sort_order": sortOrder,
		"is_active":  isActive,
	}).Error; err != nil {
		return 0, err
	}
	return grp.GroupID, nil
}

func upsertSeedTag(db *gorm.DB, t TagSeedSpec, groupID int64, tagType string, parentID *int64, sortOrder int, tagIDMap map[string]int64) error {
	labelID := t.LabelID
	if labelID == "" {
		labelID = t.Name
	}
	labelEN := t.LabelEN
	if labelEN == "" {
		labelEN = t.Name
	}

	var existing models.Tag
	err := db.Where("slug = ?", t.Slug).First(&existing).Error
	if err != nil {
		errName := db.Where("LOWER(name) = LOWER(?) AND (slug IS NULL OR slug = '')", t.Name).First(&existing).Error
		if errName != nil {
			existing = models.Tag{
				Slug:      t.Slug,
				Name:      t.Name,
				LabelID:   labelID,
				LabelEN:   labelEN,
				TagType:   tagType,
				GroupID:   &groupID,
				ParentID:  parentID,
				IsGlobal:  true,
				SortOrder: sortOrder,
				IsActive:  true,
			}
			if errCreate := db.Create(&existing).Error; errCreate != nil {
				return errCreate
			}
		} else {
			if errUpd := db.Model(&models.Tag{}).Where("tag_id = ?", existing.TagID).Updates(map[string]interface{}{
				"slug":       t.Slug,
				"name":       t.Name,
				"label_id":   labelID,
				"label_en":   labelEN,
				"tag_type":   tagType,
				"group_id":   groupID,
				"parent_id":  parentID,
				"is_global":  true,
				"sort_order": sortOrder,
				"is_active":  true,
			}).Error; errUpd != nil {
				return errUpd
			}
		}
	} else {
		if errUpd := db.Model(&models.Tag{}).Where("tag_id = ?", existing.TagID).Updates(map[string]interface{}{
			"name":       t.Name,
			"label_id":   labelID,
			"label_en":   labelEN,
			"tag_type":   tagType,
			"group_id":   groupID,
			"parent_id":  parentID,
			"is_global":  true,
			"sort_order": sortOrder,
			"is_active":  true,
		}).Error; errUpd != nil {
			return errUpd
		}
	}

	tagIDMap[t.Slug] = existing.TagID
	for idx, child := range t.Children {
		if err := upsertSeedTag(db, child, groupID, tagType, &existing.TagID, idx+1, tagIDMap); err != nil {
			return err
		}
	}
	return nil
}

func canonicalMasterTags() []TagSeedSpec {
	return []TagSeedSpec{
		// Accommodation Type
		{Slug: "guesthouse", Name: "Guesthouse", LabelID: "Guesthouse", LabelEN: "Guesthouse", Group: "accommodation-type"},
		{Slug: "hotel", Name: "Hotel", LabelID: "Hotel", LabelEN: "Hotel", Group: "accommodation-type"},
		{Slug: "villa", Name: "Villa", LabelID: "Vila", LabelEN: "Villa", Group: "accommodation-type"},
		{Slug: "homestay", Name: "Homestay", LabelID: "Homestay", LabelEN: "Homestay", Group: "accommodation-type"},
		{Slug: "hostel", Name: "Hostel", LabelID: "Hostel", LabelEN: "Hostel", Group: "accommodation-type"},
		{Slug: "bnb", Name: "B&B", LabelID: "B&B", LabelEN: "B&B", Group: "accommodation-type"},
		{Slug: "apartments", Name: "Apartments", LabelID: "Apartemen", LabelEN: "Apartments", Group: "accommodation-type"},

		// Payment & Transaction
		{Slug: "cash", Name: "Cash", LabelID: "Tunai", LabelEN: "Cash", Group: "payment-transaction"},
		{Slug: "qris-accepted", Name: "QRIS accepted", LabelID: "Menerima QRIS", LabelEN: "QRIS accepted", Group: "payment-transaction"},
		{Slug: "debit-card", Name: "Debit card", LabelID: "Kartu Debit", LabelEN: "Debit card", Group: "payment-transaction"},
		{Slug: "credit-card", Name: "Credit card", LabelID: "Kartu Kredit", LabelEN: "Credit card", Group: "payment-transaction"},
		{
			Slug: "e-wallet-accepted", Name: "E-wallet accepted", LabelID: "Menerima E-wallet", LabelEN: "E-wallet accepted", Group: "payment-transaction",
			Children: []TagSeedSpec{
				{Slug: "gopay", Name: "Gopay", LabelID: "GoPay", LabelEN: "Gopay", Group: "payment-transaction"},
				{Slug: "shopeepay", Name: "ShopeePay", LabelID: "ShopeePay", LabelEN: "ShopeePay", Group: "payment-transaction"},
				{Slug: "dana", Name: "DANA", LabelID: "DANA", LabelEN: "DANA", Group: "payment-transaction"},
				{Slug: "ovo", Name: "OVO", LabelID: "OVO", LabelEN: "OVO", Group: "payment-transaction"},
				{Slug: "linkaja", Name: "LinkAja", LabelID: "LinkAja", LabelEN: "LinkAja", Group: "payment-transaction"},
			},
		},

		// Accessibility & Facilities
		{Slug: "wheelchair-accessible", Name: "Wheelchair accessible", LabelID: "Akses Kursi Roda", LabelEN: "Wheelchair accessible", Group: "accessibility-facilities"},
		{Slug: "accessible-toilet", Name: "Accessible toilet", LabelID: "Toilet Ramah Disabilitas", LabelEN: "Accessible toilet", Group: "accessibility-facilities"},
		{Slug: "parking-available", Name: "Parking available", LabelID: "Parkir Tersedia", LabelEN: "Parking available", Group: "accessibility-facilities"},
		{Slug: "motorcycle-parking", Name: "Motorcycle parking", LabelID: "Parkir Motor", LabelEN: "Motorcycle parking", Group: "accessibility-facilities"},
		{Slug: "bicycle-parking", Name: "Bicycle parking", LabelID: "Parkir Sepeda", LabelEN: "Bicycle parking", Group: "accessibility-facilities"},
		{Slug: "near-public-transport", Name: "Near public transport", LabelID: "Dekat Transportasi Umum", LabelEN: "Near public transport", Group: "accessibility-facilities"},
		{Slug: "restaurant", Name: "Restaurant", LabelID: "Restoran", LabelEN: "Restaurant", Group: "accessibility-facilities"},
		{Slug: "lounge", Name: "Lounge", LabelID: "Lounge", LabelEN: "Lounge", Group: "accessibility-facilities"},
		{Slug: "laundry", Name: "Laundry", LabelID: "Laundry", LabelEN: "Laundry", Group: "accessibility-facilities"},
		{Slug: "conference-meeting-room", Name: "Conference & Meeting Room", LabelID: "Ruang Konferensi & Rapat", LabelEN: "Conference & Meeting Room", Group: "accessibility-facilities"},
		{Slug: "pool", Name: "Pool", LabelID: "Kolam Renang", LabelEN: "Pool", Group: "accessibility-facilities"},
		{Slug: "room-service", Name: "Room Service", LabelID: "Layanan Kamar", LabelEN: "Room Service", Group: "accessibility-facilities"},
		{Slug: "fitness-centre", Name: "Fitness Centre", LabelID: "Pusat Kebugaran", LabelEN: "Fitness Centre", Group: "accessibility-facilities"},
		{Slug: "spa-wellness", Name: "Spa & Wellness", LabelID: "Spa & Kebugaran", LabelEN: "Spa & Wellness", Group: "accessibility-facilities"},
		{Slug: "children-facilities", Name: "Children Facilities", LabelID: "Fasilitas Anak", LabelEN: "Children Facilities", Group: "accessibility-facilities"},
		{Slug: "24-hour-front-desk", Name: "24 Hour Front desk", LabelID: "Resepsionis 24 Jam", LabelEN: "24 Hour Front desk", Group: "accessibility-facilities"},
		{Slug: "late-check-out", Name: "Late Check-out", LabelID: "Late Check-out", LabelEN: "Late Check-out", Group: "accessibility-facilities"},
		{Slug: "late-check-in", Name: "Late Check-in", LabelID: "Late Check-in", LabelEN: "Late Check-in", Group: "accessibility-facilities"},
		{Slug: "elevator", Name: "Elevator", LabelID: "Lift / Elevator", LabelEN: "Elevator", Group: "accessibility-facilities"},
		{Slug: "prayer-room-musholla", Name: "Prayer room (Musholla)", LabelID: "Musholla / Ruang Ibadah", LabelEN: "Prayer room (Musholla)", Group: "accessibility-facilities"},

		// Bed Sizes
		{Slug: "single-bed", Name: "Single Bed", LabelID: "Single Bed", LabelEN: "Single Bed", Group: "bed-sizes"},
		{Slug: "double-bed", Name: "Double Bed", LabelID: "Double Bed", LabelEN: "Double Bed", Group: "bed-sizes"},
		{Slug: "queen", Name: "Queen", LabelID: "Queen Bed", LabelEN: "Queen", Group: "bed-sizes"},
		{Slug: "king", Name: "King", LabelID: "King Bed", LabelEN: "King", Group: "bed-sizes"},

		// Room Features
		{Slug: "air-conditioner", Name: "Air-Conditioner", LabelID: "AC Kamar", LabelEN: "Air-Conditioner", Group: "room-features"},
		{Slug: "inner-bathroom", Name: "Inner Bathroom", LabelID: "Kamar Mandi Dalam", LabelEN: "Inner Bathroom", Group: "room-features"},
		{Slug: "smart-tv", Name: "Smart TV", LabelID: "Smart TV", LabelEN: "Smart TV", Group: "room-features"},
		{Slug: "smoking", Name: "Smoking", LabelID: "Kamar Merokok", LabelEN: "Smoking", Group: "room-features"},
		{Slug: "non-smoking", Name: "Non-Smoking", LabelID: "Kamar Bebas Rokok", LabelEN: "Non-Smoking", Group: "room-features"},
		{Slug: "refrigerator", Name: "Refrigerator", LabelID: "Kulkas", LabelEN: "Refrigerator", Group: "room-features"},
		{Slug: "baby-cribs", Name: "Baby Cribs", LabelID: "Tempat Tidur Bayi", LabelEN: "Baby Cribs", Group: "room-features"},
		{Slug: "connecting-room", Name: "Connecting Room", LabelID: "Kamar Terhubung", LabelEN: "Connecting Room", Group: "room-features"},
		{Slug: "hairdryer", Name: "Hairdryer", LabelID: "Pengering Rambut", LabelEN: "Hairdryer", Group: "room-features"},

		// Service & Availability
		{Slug: "reservation-available", Name: "Reservation available", LabelID: "Tersedia Reservasi", LabelEN: "Reservation available", Group: "service-availability"},
		{Slug: "walk-in-available", Name: "Walk-in available", LabelID: "Tersedia Walk-in", LabelEN: "Walk-in available", Group: "service-availability"},
		{Slug: "pre-order-available", Name: "Pre-order available", LabelID: "Tersedia Pre-order", LabelEN: "Pre-order available", Group: "service-availability"},
		{Slug: "home-service", Name: "Home service", LabelID: "Layanan ke Rumah", LabelEN: "Home service", Group: "service-availability"},
		{Slug: "delivery-available", Name: "Delivery available", LabelID: "Tersedia Pengiriman", LabelEN: "Delivery available", Group: "service-availability"},
		{Slug: "pickup-available", Name: "Pickup available", LabelID: "Tersedia Ambil di Tempat", LabelEN: "Pickup available", Group: "service-availability"},
		{Slug: "on-site-service", Name: "On-site service", LabelID: "Layanan di Tempat", LabelEN: "On-site service", Group: "service-availability"},
		{Slug: "delivery-only", Name: "Delivery Only", LabelID: "Hanya Pengiriman", LabelEN: "Delivery Only", Group: "service-availability"},
		{Slug: "dine-in-only", Name: "Dine-in Only", LabelID: "Hanya Makan di Tempat", LabelEN: "Dine-in Only", Group: "service-availability"},
		{Slug: "pick-up-only", Name: "Pick-up Only", LabelID: "Hanya Ambil di Tempat", LabelEN: "Pick-up Only", Group: "service-availability"},

		// Experience & Environment
		{
			Slug: "pet-friendly", Name: "Pet friendly", LabelID: "Ramah Hewan Peliharaan", LabelEN: "Pet friendly", Group: "experience-environment",
			Children: []TagSeedSpec{
				{Slug: "small-breed-only", Name: "Small breed only", LabelID: "Khusus Ras Kecil", LabelEN: "Small breed only", Group: "experience-environment"},
				{Slug: "all-breed", Name: "All breed", LabelID: "Semua Ras", LabelEN: "All breed", Group: "experience-environment"},
				{Slug: "cat-only", Name: "Cat only", LabelID: "Khusus Kucing", LabelEN: "Cat only", Group: "experience-environment"},
				{Slug: "dogs-only", Name: "Dogs only", LabelID: "Khusus Anjing", LabelEN: "Dogs only", Group: "experience-environment"},
			},
		},
		{Slug: "indoor-smoking-area", Name: "Indoor smoking area", LabelID: "Area Merokok Dalam Ruangan", LabelEN: "Indoor smoking area", Group: "experience-environment"},
		{Slug: "outdoor-smoking-area", Name: "Outdoor smoking area", LabelID: "Area Merokok Luar Ruangan", LabelEN: "Outdoor smoking area", Group: "experience-environment"},
		{Slug: "env-non-smoking", Name: "Non-smoking", LabelID: "Bebas Asap Rokok", LabelEN: "Non-smoking", Group: "experience-environment"},
		{Slug: "wifi-available", Name: "Wi-Fi available", LabelID: "Tersedia Wi-Fi", LabelEN: "Wi-Fi available", Group: "experience-environment"},
		{Slug: "outdoor-seating", Name: "Outdoor seating", LabelID: "Tempat Duduk Luar Ruangan", LabelEN: "Outdoor seating", Group: "experience-environment"},
		{Slug: "indoor-seating", Name: "Indoor seating", LabelID: "Tempat Duduk Dalam Ruangan", LabelEN: "Indoor seating", Group: "experience-environment"},
		{Slug: "air-conditioned", Name: "Air-conditioned", LabelID: "Ber-AC", LabelEN: "Air-conditioned", Group: "experience-environment"},
		{Slug: "quiet-place", Name: "Quiet place", LabelID: "Tempat Tenang", LabelEN: "Quiet place", Group: "experience-environment"},
		{Slug: "live-music", Name: "Live music", LabelID: "Live Music", LabelEN: "Live music", Group: "experience-environment"},
		{Slug: "aesthetic-instagrammable", Name: "Aesthetic / Instagrammable", LabelID: "Estetik / Instagrammable", LabelEN: "Aesthetic / Instagrammable", Group: "experience-environment"},

		// Dietary & Special Needs
		{Slug: "halal-certified", Name: "Halal certified", LabelID: "Bersertifikat Halal", LabelEN: "Halal certified", Group: "dietary-special-needs"},
		{Slug: "non-halal", Name: "Non-Halal", LabelID: "Non-Halal", LabelEN: "Non-Halal", Group: "dietary-special-needs"},
		{Slug: "vegetarian-friendly", Name: "Vegetarian friendly", LabelID: "Ramah Vegetarian", LabelEN: "Vegetarian friendly", Group: "dietary-special-needs"},
		{Slug: "vegan-friendly", Name: "Vegan friendly", LabelID: "Ramah Vegan", LabelEN: "Vegan friendly", Group: "dietary-special-needs"},
		{Slug: "gluten-free-options", Name: "Gluten-free options", LabelID: "Opsi Bebas Gluten", LabelEN: "Gluten-free options", Group: "dietary-special-needs"},
		{Slug: "sugar-free-options", Name: "Sugar-free options", LabelID: "Opsi Bebas Gula", LabelEN: "Sugar-free options", Group: "dietary-special-needs"},
		{Slug: "healthy-options", Name: "Healthy options", LabelID: "Opsi Makanan Sehat", LabelEN: "Healthy options", Group: "dietary-special-needs"},

		// Audience & Usage
		{Slug: "family-friendly", Name: "Family friendly", LabelID: "Ramah Keluarga", LabelEN: "Family friendly", Group: "audience-usage"},
		{Slug: "kids-friendly", Name: "Kids friendly", LabelID: "Ramah Anak", LabelEN: "Kids friendly", Group: "audience-usage"},
		{Slug: "suitable-for-groups", Name: "Suitable for groups", LabelID: "Cocok untuk Rombongan", LabelEN: "Suitable for groups", Group: "audience-usage"},
		{Slug: "solo-friendly", Name: "Solo-friendly", LabelID: "Nyaman untuk Sendiri", LabelEN: "Solo-friendly", Group: "audience-usage"},
		{Slug: "work-friendly", Name: "Work-friendly", LabelID: "Nyaman untuk Kerja / Laptop", LabelEN: "Work-friendly", Group: "audience-usage"},
		{Slug: "meeting-friendly", Name: "Meeting-friendly", LabelID: "Cocok untuk Meeting", LabelEN: "Meeting-friendly", Group: "audience-usage"},
	}
}

func canonicalCategoryRules() []CategoryRuleSpec {
	paymentFull := []string{"cash", "qris-accepted", "debit-card", "credit-card", "e-wallet-accepted", "gopay", "shopeepay", "dana", "ovo", "linkaja"}
	paymentBasic := []string{"cash", "debit-card", "credit-card"}
	accessStandard := []string{"wheelchair-accessible", "accessible-toilet", "parking-available", "motorcycle-parking", "bicycle-parking", "near-public-transport"}
	accessWithMusholla := append(append([]string{}, accessStandard...), "prayer-room-musholla")
	petFriendlyFull := []string{"pet-friendly", "small-breed-only", "all-breed", "cat-only", "dogs-only"}
	expFull := append(append([]string{}, petFriendlyFull...), "indoor-smoking-area", "outdoor-smoking-area", "env-non-smoking", "wifi-available", "outdoor-seating", "indoor-seating", "air-conditioned", "quiet-place", "live-music", "aesthetic-instagrammable")

	join := func(slices ...[]string) []string {
		var res []string
		for _, s := range slices {
			res = append(res, s...)
		}
		return res
	}

	return []CategoryRuleSpec{
		{
			Slug: "akomodasi-perjalanan", Name: "Akomodasi Perjalanan",
			TagSlugs: join(
				[]string{"guesthouse", "hotel", "villa", "homestay", "hostel", "bnb", "apartments"},
				paymentFull,
				[]string{"wheelchair-accessible", "parking-available", "motorcycle-parking", "bicycle-parking", "near-public-transport", "restaurant", "lounge", "laundry", "conference-meeting-room", "pool", "room-service", "fitness-centre", "spa-wellness", "children-facilities", "24-hour-front-desk", "late-check-out", "late-check-in", "elevator", "prayer-room-musholla"},
				[]string{"single-bed", "double-bed", "queen", "king"},
				[]string{"air-conditioner", "inner-bathroom", "smart-tv", "smoking", "non-smoking", "refrigerator", "baby-cribs", "connecting-room", "hairdryer"},
			),
		},
		{
			Slug: "alat-tulis-buku", Name: "Alat Tulis & Buku",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"pre-order-available", "delivery-available", "pickup-available", "delivery-only", "pick-up-only"}),
		},
		{
			Slug: "bahan-makanan-kebutuhan", Name: "Bahan Makanan & Kebutuhan",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"pre-order-available", "delivery-available", "pickup-available", "delivery-only", "pick-up-only"}),
		},
		{
			Slug: "elektronik", Name: "Elektronik",
			TagSlugs: join(paymentFull, accessStandard, []string{"pre-order-available", "delivery-available", "pickup-available"}),
		},
		{
			Slug: "hadiah-souvenir", Name: "Hadiah & Souvenir",
			TagSlugs: join(paymentFull, accessStandard, []string{"pre-order-available", "delivery-available", "pickup-available", "delivery-only", "pick-up-only"}),
		},
		{
			Slug: "hewan-peliharaan", Name: "Hewan Peliharaan",
			TagSlugs: join(paymentFull, accessStandard, []string{"delivery-available", "pickup-available", "delivery-only", "pick-up-only"}),
		},
		{
			Slug: "hiburan-hobi", Name: "Hiburan & Hobi",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"reservation-available", "home-service", "on-site-service"}, expFull),
		},
		{
			Slug: "jasa", Name: "Jasa",
			TagSlugs: join(paymentFull, []string{"reservation-available", "delivery-available", "pickup-available", "delivery-only", "home-service", "on-site-service"}),
		},
		{
			Slug: "kecantikan", Name: "Kecantikan",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"reservation-available", "home-service", "on-site-service"}),
		},
		{
			Slug: "kesehatan-medis", Name: "Kesehatan & Medis",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"reservation-available", "home-service", "on-site-service"}),
		},
		{
			Slug: "layanan-kebersihan", Name: "Layanan Kebersihan",
			TagSlugs: paymentFull,
		},
		{
			Slug: "layanan-profesional", Name: "Layanan Profesional",
			TagSlugs: join(paymentFull, []string{"reservation-available", "home-service", "on-site-service"}),
		},
		{
			Slug: "makanan-minuman", Name: "Makanan & Minuman",
			TagSlugs: join(
				[]string{"halal-certified", "non-halal", "vegetarian-friendly", "vegan-friendly", "gluten-free-options", "sugar-free-options", "healthy-options"},
				paymentFull,
				accessWithMusholla,
				[]string{"reservation-available", "walk-in-available", "pre-order-available", "home-service", "delivery-available", "pickup-available", "on-site-service", "delivery-only", "dine-in-only", "pick-up-only"},
				expFull,
				[]string{"family-friendly", "kids-friendly", "suitable-for-groups", "solo-friendly", "work-friendly", "meeting-friendly"},
			),
		},
		{
			Slug: "mode-pakaian", Name: "Mode & Pakaian",
			TagSlugs: join(paymentFull, accessWithMusholla),
		},
		{
			Slug: "olahraga-kebugaran", Name: "Olahraga & Kebugaran",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"reservation-available", "home-service", "on-site-service"}),
		},
		{
			Slug: "otomotif", Name: "Otomotif",
			TagSlugs: join(paymentFull, []string{"indoor-smoking-area", "outdoor-smoking-area", "env-non-smoking", "wifi-available", "air-conditioned"}, accessWithMusholla, []string{"reservation-available", "home-service", "on-site-service"}),
		},
		{
			Slug: "pendidikan-keterampilan", Name: "Pendidikan & Keterampilan",
			TagSlugs: join(paymentFull, []string{"air-conditioned", "wifi-available", "reservation-available", "home-service", "on-site-service"}),
		},
		{
			Slug: "perlengkapan-rumah", Name: "Perlengkapan Rumah",
			TagSlugs: join(paymentFull, accessStandard),
		},
		{
			Slug: "properti", Name: "Properti",
			TagSlugs: join(paymentBasic, accessWithMusholla),
		},
		{
			Slug: "tempat-tinggal", Name: "Tempat Tinggal",
			TagSlugs: join(paymentBasic, accessWithMusholla),
		},
		{
			Slug: "lainnya", Name: "Lainnya",
			TagSlugs: join(paymentFull, accessWithMusholla, []string{"reservation-available", "walk-in-available", "pre-order-available", "delivery-available", "pickup-available", "home-service", "on-site-service"}),
		},
	}
}
