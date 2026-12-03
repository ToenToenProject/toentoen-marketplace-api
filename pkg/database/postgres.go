package database

import (
	"fmt"
	"log"
	"time"

	"toentoen-backend/internal/config"
	"toentoen-backend/internal/domain/shared/models"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

func ConnectDB() {
	sslMode := config.Envs.DBSSLMode
	if sslMode == "" {
		sslMode = "disable"
	}

	dsn := fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s port=%s sslmode=%s TimeZone=Asia/Jakarta",
		config.Envs.DBHost,
		config.Envs.DBUser,
		config.Envs.DBPass,
		config.Envs.DBName,
		config.Envs.DBPort,
		sslMode,
	)

	gormLogLevel := logger.Warn
	if config.Envs == nil || config.Envs.AppEnv != "production" {
		gormLogLevel = logger.Info
	}

	var err error
	DB, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(gormLogLevel),
		DisableForeignKeyConstraintWhenMigrating: true,
		IgnoreRelationshipsWhenMigrating:         true,
	})
	if err != nil {
		log.Fatal("Failed to connect to database. \n", err)
	}

	log.Println("🚀 Connected to Database successfully")

	// Configure database connection pooling.
	sqlDB, err := DB.DB()
	if err != nil {
		log.Fatalf("Failed to retrieve generic database object from GORM: %v", err)
	}

	maxOpen := config.Envs.DBMaxOpenConns
	if maxOpen <= 0 {
		maxOpen = 50
	}
	maxIdle := config.Envs.DBMaxIdleConns
	if maxIdle <= 0 {
		maxIdle = 15
	}
	connMaxLifetime := time.Duration(config.Envs.DBConnMaxLifetimeMinutes) * time.Minute
	if connMaxLifetime <= 0 {
		connMaxLifetime = 30 * time.Minute
	}
	connMaxIdleTime := time.Duration(config.Envs.DBConnMaxIdleTimeMinutes) * time.Minute
	if connMaxIdleTime <= 0 {
		connMaxIdleTime = 5 * time.Minute
	}

	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(connMaxLifetime)
	sqlDB.SetConnMaxIdleTime(connMaxIdleTime)

	log.Printf("🔌 Database connection pool initialized: max_open=%d, max_idle=%d, lifetime=%v, idle_time=%v",
		maxOpen, maxIdle, connMaxLifetime, connMaxIdleTime)


	if !config.Envs.EnableAutoMigrate {
		log.Println("ℹ️ AutoMigrate dinonaktifkan (ENABLE_AUTO_MIGRATE=false) — menjalankan aplikasi dengan izin least privilege")
		return
	}

	// Auto-migrate models individually so one model issue does not block others
	modelsToMigrate := []interface{}{
		&models.Owner{},
		&models.BusinessAdmin{},
		&models.BusinessAdminAssignment{},
		&models.CSChatSession{},
		&models.CSChatMessage{},
		&models.SupportTicket{},
		&models.SupportTicketAttachment{},
		&models.DirectBusinessConversation{},
		&models.DirectBusinessMessage{},
		&models.BusinessTransferRequest{},
		&models.UserPostInteraction{},
		&models.UserCategoryAffinity{},
		&models.Signal{},
		&models.SignalTag{},
		&models.SignalImage{},
		&models.SignalCategory{},
		&models.SignalConversation{},
		&models.SignalMessage{},
		&models.Product{},
		&models.ProductPackageItem{},
		&models.Promotion{},
		&models.PromotionProduct{},
		&models.PromotionBundleItem{},
		&models.PromotionEvent{},
		&models.BusinessNameHistory{},
		&models.DeviceToken{},
		&models.BusinessPost{},
		&models.BusinessLike{},
		&models.SearchSynonym{},
		&models.SearchLog{},
		&models.UserNotification{},
		&models.ProductWishlist{},
		&models.Report{},
		&models.BusinessAdminShift{},
		&models.TagGroup{},
		&models.CategoryTagRule{},
		&models.Review{},
		&models.BusinessReviewLike{},
		&models.BusinessReviewComment{},
		&models.BusinessReviewCommentLike{},
		&models.ProductReview{},
		&models.ProductReviewLike{},
		&models.ProductReviewComment{},
		&models.ProductReviewCommentLike{},
		&models.ProductComment{},
		&models.ProductCommentLike{},
		&models.ProductCommentReport{},
		&models.Province{},
		&models.City{},
	}
	for _, m := range modelsToMigrate {
		if err := DB.AutoMigrate(m); err != nil {
			log.Printf("⚠️ AutoMigrate model %T: %v", m, err)
		}
	}

	// Ensure columns in owners, business_admins, and businesses can store encrypted ciphertext (TEXT)
	alterQueries := []string{
		`ALTER TYPE enum_business_status ADD VALUE IF NOT EXISTS 'deleted'`,
		`ALTER TABLE owners ALTER COLUMN ktp_number TYPE TEXT`,
		`ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_username_key`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_username_role ON accounts (LOWER(username), role) WHERE username IS NOT NULL AND username != ''`,
		`ALTER TABLE owners ALTER COLUMN ktp_photo_url TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_name TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_gender TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_address TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_rt_rw TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_village TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_district TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_religion TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_occupation TYPE TEXT`,
		`ALTER TABLE owners ALTER COLUMN ktp_citizenship TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_number TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_photo_url TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_name TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_gender TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_address TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_rt_rw TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_village TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_district TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_religion TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_occupation TYPE TEXT`,
		`ALTER TABLE business_admins ALTER COLUMN ktp_citizenship TYPE TEXT`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS custom_category VARCHAR(100)`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS nib TEXT`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS country VARCHAR(100)`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS google_maps_link TEXT`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS is_location_shared BOOLEAN DEFAULT false`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS venue_name TEXT`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS event_start_date DATE`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS event_end_date DATE`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS event_schedules JSONB DEFAULT '[]'::jsonb`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS social_websites JSONB DEFAULT '[]'::jsonb`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS custom_tags JSONB DEFAULT '[]'::jsonb`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS hashtags JSONB DEFAULT '[]'::jsonb`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS last_schedule_reminded_at TIMESTAMPTZ`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS deletion_scheduled_at TIMESTAMPTZ`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS deletion_initiated_by VARCHAR(20)`,
		`ALTER TABLE business_categories ADD COLUMN IF NOT EXISTS slug VARCHAR(120)`,
		`ALTER TABLE business_categories ADD COLUMN IF NOT EXISTS sort_order INT DEFAULT 0`,
		`ALTER TABLE business_categories ADD COLUMN IF NOT EXISTS is_active BOOLEAN DEFAULT true`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_business_categories_slug ON business_categories (slug) WHERE slug IS NOT NULL`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS slug VARCHAR(120)`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS group_id BIGINT`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS tag_type VARCHAR(50) DEFAULT 'characteristic'`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS sort_order INT DEFAULT 0`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS is_active BOOLEAN DEFAULT true`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_business_tags_slug ON business_tags (slug) WHERE slug IS NOT NULL`,
		`ALTER TABLE business_has_tags ADD COLUMN IF NOT EXISTS category_id BIGINT NOT NULL DEFAULT 0`,
		`DO $$ BEGIN IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'business_has_tags'::regclass AND contype = 'p') THEN ALTER TABLE business_has_tags DROP CONSTRAINT business_has_tags_pkey; END IF; ALTER TABLE business_has_tags ADD PRIMARY KEY (business_id, category_id, tag_id); EXCEPTION WHEN duplicate_table OR others THEN NULL; END $$`,
		`ALTER TABLE businesses ALTER COLUMN nib TYPE TEXT`,
		`ALTER TABLE signals ADD COLUMN IF NOT EXISTS min_budget NUMERIC`,
		`ALTER TABLE signals ADD COLUMN IF NOT EXISTS max_budget NUMERIC`,
		`ALTER TABLE signals ADD COLUMN IF NOT EXISTS max_offers INTEGER DEFAULT 5`,
		`ALTER TABLE signals ADD COLUMN IF NOT EXISTS offer_count INTEGER DEFAULT 0`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS is_live BOOLEAN DEFAULT false`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS live_platform VARCHAR(50)`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS live_started_at TIMESTAMPTZ`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS last_live_notified_at TIMESTAMPTZ`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS certificates jsonb DEFAULT '[]'::jsonb`,
		`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='businesses' AND column_name='verification_status') THEN ALTER TABLE businesses ADD COLUMN verification_status VARCHAR(30) NOT NULL DEFAULT 'pending'; ALTER TABLE businesses ADD COLUMN IF NOT EXISTS rejection_reason TEXT; UPDATE businesses SET verification_status = 'approved' WHERE is_active = true AND status != 'deleted'; END IF; END $$`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS verification_status VARCHAR(30) NOT NULL DEFAULT 'pending'`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS rejection_reason TEXT`,
		`ALTER TABLE tag_groups ADD COLUMN IF NOT EXISTS label_id VARCHAR(255) NOT NULL DEFAULT ''`,
		`ALTER TABLE tag_groups ADD COLUMN IF NOT EXISTS label_en VARCHAR(255) NOT NULL DEFAULT ''`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS label_id VARCHAR(255) NOT NULL DEFAULT ''`,
		`ALTER TABLE business_tags ADD COLUMN IF NOT EXISTS label_en VARCHAR(255) NOT NULL DEFAULT ''`,
		`UPDATE businesses SET certificates = '[]'::jsonb WHERE certificates IS NULL`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMP`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS phone_verified_at TIMESTAMP`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS profile_picture_url TEXT`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS accepted_terms_at TIMESTAMPTZ`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS terms_version VARCHAR(50)`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS accepted_privacy_at TIMESTAMPTZ`,
		`ALTER TABLE accounts ADD COLUMN IF NOT EXISTS privacy_version VARCHAR(50)`,
		`DO $$ BEGIN IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='accounts' AND column_name='fullname') THEN ALTER TABLE accounts ALTER COLUMN fullname DROP NOT NULL; END IF; END $$`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS kyc_status VARCHAR(20) NOT NULL DEFAULT 'unverified'`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS kyc_rejection_reason TEXT`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS kyc_submitted_at TIMESTAMP`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS kyc_verified_at TIMESTAMP`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS selfie_photo_url TEXT`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS kyc_status VARCHAR(20) NOT NULL DEFAULT 'unverified'`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS kyc_rejection_reason TEXT`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS kyc_submitted_at TIMESTAMP`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS kyc_verified_at TIMESTAMP`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS selfie_photo_url TEXT`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS ktp_number_blind_index VARCHAR(64)`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS ktp_birth_province TEXT`,
		`ALTER TABLE owners ADD COLUMN IF NOT EXISTS ktp_birth_city TEXT`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS ktp_number_blind_index VARCHAR(64)`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS ktp_birth_province TEXT`,
		`ALTER TABLE business_admins ADD COLUMN IF NOT EXISTS ktp_birth_city TEXT`,
		`CREATE INDEX IF NOT EXISTS idx_owners_ktp_blind_idx ON owners (ktp_number_blind_index) WHERE ktp_number_blind_index IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_business_admins_ktp_blind_idx ON business_admins (ktp_number_blind_index) WHERE ktp_number_blind_index IS NOT NULL`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS is_notify_owner_enabled BOOLEAN DEFAULT true`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS supervisor_id VARCHAR(64)`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS rejection_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS last_rejected_at TIMESTAMPTZ`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS confirmed_open_date DATE`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS confirmed_overtime_date DATE`,
		`ALTER TABLE reviews ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ`,
		`ALTER TABLE reviews ADD COLUMN IF NOT EXISTS like_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE reviews ADD COLUMN IF NOT EXISTS comment_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE product_reviews ADD COLUMN IF NOT EXISTS like_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE business_review_comments ADD COLUMN IF NOT EXISTS like_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE product_review_comments ADD COLUMN IF NOT EXISTS like_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE product_comments ADD COLUMN IF NOT EXISTS like_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE product_comments ADD COLUMN IF NOT EXISTS replies_count INT NOT NULL DEFAULT 0`,
		`ALTER TABLE product_comments ADD COLUMN IF NOT EXISTS replied_to_account_id VARCHAR(100)`,
		`ALTER TABLE product_comments ADD COLUMN IF NOT EXISTS replied_to_account_name VARCHAR(255)`,
		`ALTER TABLE product_comments ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ`,
		`ALTER TABLE business_admin_assignments ADD COLUMN IF NOT EXISTS permissions JSONB DEFAULT '{}'::jsonb`,
		`ALTER TABLE signals ADD COLUMN IF NOT EXISTS location geography(Point, 4326)`,
		`ALTER TABLE business_posts ADD COLUMN IF NOT EXISTS is_promotion BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE business_posts ADD COLUMN IF NOT EXISTS promotion_id VARCHAR(50)`,
		`ALTER TABLE business_posts ADD COLUMN IF NOT EXISTS promotion_end_at TIMESTAMPTZ`,
		`UPDATE business_posts bp SET promotion_end_at = p.end_at FROM promotions p WHERE bp.promotion_id = p.promotion_id AND bp.promotion_end_at IS NULL`,
		`UPDATE business_posts SET promotion_end_at = created_at + INTERVAL '7 days' WHERE is_promotion = true AND promotion_end_at IS NULL`,
		`UPDATE business_posts SET is_promotion = false, updated_at = NOW() WHERE is_promotion = true AND ((promotion_id IN (SELECT promotion_id FROM promotions WHERE status IN ('ended', 'stopped') OR end_at <= NOW())) OR (promotion_end_at IS NOT NULL AND promotion_end_at <= NOW()))`,
		`ALTER TABLE businesses ADD COLUMN IF NOT EXISTS like_count INT DEFAULT 0`,
		`CREATE TABLE IF NOT EXISTS business_likes (
			account_id VARCHAR NOT NULL,
			business_id VARCHAR NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			PRIMARY KEY (account_id, business_id),
			FOREIGN KEY (account_id) REFERENCES accounts (account_id) ON DELETE CASCADE,
			FOREIGN KEY (business_id) REFERENCES businesses (business_id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_business_likes_business_id ON business_likes (business_id)`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS is_package BOOLEAN NOT NULL DEFAULT false`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS original_package_price NUMERIC(15,2) NULL`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS base_effective_price NUMERIC(15,2) NULL`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS package_savings_amount NUMERIC(15,2) NULL`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS package_savings_percentage NUMERIC(5,2) NULL`,
		`CREATE INDEX IF NOT EXISTS idx_products_is_package ON products (is_package)`,
		`DO $$
		BEGIN
			IF EXISTS (
				SELECT 1 FROM information_schema.table_constraints 
				WHERE constraint_name = 'fk_product_comments_account' AND table_name = 'product_comments'
			) THEN
				ALTER TABLE product_comments DROP CONSTRAINT fk_product_comments_account;
			END IF;
			IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'product_comments') THEN
				ALTER TABLE product_comments 
					ADD CONSTRAINT fk_product_comments_account 
					FOREIGN KEY (account_id) REFERENCES accounts(account_id) ON DELETE CASCADE;
			END IF;
			IF EXISTS (
				SELECT 1 FROM information_schema.table_constraints 
				WHERE constraint_name = 'fk_product_comments_replied_account' AND table_name = 'product_comments'
			) THEN
				ALTER TABLE product_comments DROP CONSTRAINT fk_product_comments_replied_account;
			END IF;
			IF EXISTS (
				SELECT 1 FROM information_schema.columns 
				WHERE table_name = 'product_comments' AND column_name = 'replied_to_account_id'
			) THEN
				ALTER TABLE product_comments 
					ADD CONSTRAINT fk_product_comments_replied_account 
					FOREIGN KEY (replied_to_account_id) REFERENCES accounts(account_id) ON DELETE SET NULL;
			END IF;
		END $$;`,
		`DO $$
		DECLARE
			r RECORD;
		BEGIN
			-- Cascade delete untuk bukti laporan bisnis (business_report_evidences -> business_reports)
			FOR r IN (
				SELECT tc.constraint_name 
				FROM information_schema.table_constraints tc 
				JOIN information_schema.key_column_usage kcu 
				  ON tc.constraint_name = kcu.constraint_name 
				 AND tc.table_schema = kcu.table_schema
				WHERE tc.constraint_type = 'FOREIGN KEY' 
				  AND tc.table_name = 'business_report_evidences' 
				  AND kcu.column_name = 'report_id'
			) LOOP
				EXECUTE 'ALTER TABLE business_report_evidences DROP CONSTRAINT ' || quote_ident(r.constraint_name);
			END LOOP;

			IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'business_report_evidences') THEN
				ALTER TABLE business_report_evidences 
					ADD CONSTRAINT fk_business_reports_evidence 
					FOREIGN KEY (report_id) REFERENCES business_reports(report_id) ON DELETE CASCADE;
			END IF;

			-- Cascade delete untuk bukti laporan post (business_post_report_evidences -> business_post_reports)
			FOR r IN (
				SELECT tc.constraint_name 
				FROM information_schema.table_constraints tc 
				JOIN information_schema.key_column_usage kcu 
				  ON tc.constraint_name = kcu.constraint_name 
				 AND tc.table_schema = kcu.table_schema
				WHERE tc.constraint_type = 'FOREIGN KEY' 
				  AND tc.table_name = 'business_post_report_evidences' 
				  AND kcu.column_name = 'report_id'
			) LOOP
				EXECUTE 'ALTER TABLE business_post_report_evidences DROP CONSTRAINT ' || quote_ident(r.constraint_name);
			END LOOP;

			IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'business_post_report_evidences') THEN
				ALTER TABLE business_post_report_evidences 
					ADD CONSTRAINT fk_business_post_reports_evidence 
					FOREIGN KEY (report_id) REFERENCES business_post_reports(report_id) ON DELETE CASCADE;
			END IF;
		END $$;`,
		`DO $$
		DECLARE
			r RECORD;
		BEGIN
			-- Hapus seluruh constraint UNIQUE global lama pada kolom email dan phone_number di tabel accounts
			FOR r IN (
				SELECT tc.constraint_name 
				FROM information_schema.table_constraints tc 
				JOIN information_schema.key_column_usage kcu 
				  ON tc.constraint_name = kcu.constraint_name 
				 AND tc.table_schema = kcu.table_schema
				WHERE tc.constraint_type = 'UNIQUE' 
				  AND tc.table_name = 'accounts' 
				  AND kcu.column_name IN ('email', 'phone_number')
			) LOOP
				EXECUTE 'ALTER TABLE accounts DROP CONSTRAINT IF EXISTS ' || quote_ident(r.constraint_name);
			END LOOP;

			-- Hapus indeks unik lama jika dibuat sebagai standalone index
			DROP INDEX IF EXISTS idx_accounts_email;
			DROP INDEX IF EXISTS idx_accounts_phone_number;
			DROP INDEX IF EXISTS accounts_email_key;
			DROP INDEX IF EXISTS accounts_phone_number_key;
			DROP INDEX IF EXISTS uq_accounts_email;
			DROP INDEX IF EXISTS uq_accounts_phone;

			-- Hapus indeks merchant yang menggabungkan owner & business_admin
			DROP INDEX IF EXISTS uq_accounts_merchant_email;
			DROP INDEX IF EXISTS uq_accounts_merchant_phone;

			-- Buat Partial Unique Index terpisah untuk setiap peran (customer, owner, business_admin):
			-- 1) Role Customer: 1 email/nomor unik untuk customer
			CREATE UNIQUE INDEX IF NOT EXISTS uq_accounts_customer_email 
				ON accounts (LOWER(email)) 
				WHERE role = 'customer' AND email IS NOT NULL AND email != '';

			CREATE UNIQUE INDEX IF NOT EXISTS uq_accounts_customer_phone 
				ON accounts (phone_number) 
				WHERE role = 'customer' AND phone_number IS NOT NULL AND phone_number != '';

			-- 2) Role Owner: 1 email/nomor unik untuk owner
			CREATE UNIQUE INDEX IF NOT EXISTS uq_accounts_owner_email 
				ON accounts (LOWER(email)) 
				WHERE role = 'owner' AND email IS NOT NULL AND email != '';

			CREATE UNIQUE INDEX IF NOT EXISTS uq_accounts_owner_phone 
				ON accounts (phone_number) 
				WHERE role = 'owner' AND phone_number IS NOT NULL AND phone_number != '';

			-- 3) Role Business Admin: 1 email/nomor unik untuk admin toko
			CREATE UNIQUE INDEX IF NOT EXISTS uq_accounts_admin_email 
				ON accounts (LOWER(email)) 
				WHERE role = 'business_admin' AND email IS NOT NULL AND email != '';

			CREATE UNIQUE INDEX IF NOT EXISTS uq_accounts_admin_phone 
				ON accounts (phone_number) 
				WHERE role = 'business_admin' AND phone_number IS NOT NULL AND phone_number != '';
		END $$;`,
		`CREATE TABLE IF NOT EXISTS signal_categories (
			signal_id VARCHAR(50) NOT NULL REFERENCES signals(signal_id) ON DELETE CASCADE,
			category_id BIGINT NOT NULL REFERENCES business_categories(category_id) ON DELETE CASCADE,
			PRIMARY KEY (signal_id, category_id)
		);
		CREATE INDEX IF NOT EXISTS idx_signal_categories_category_id ON signal_categories(category_id);
		INSERT INTO signal_categories (signal_id, category_id)
		SELECT signal_id, category_id FROM signals
		WHERE category_id IS NOT NULL
		ON CONFLICT DO NOTHING;`,
		`ALTER TABLE promotions ADD COLUMN IF NOT EXISTS promotion_type VARCHAR(20) NOT NULL DEFAULT 'per_product';
		ALTER TABLE promotions ADD COLUMN IF NOT EXISTS package_name VARCHAR(100) NULL;
		ALTER TABLE promotions ADD COLUMN IF NOT EXISTS package_price NUMERIC(15,2) NULL;
		ALTER TABLE promotions ADD COLUMN IF NOT EXISTS package_image VARCHAR(500) NULL;
		ALTER TABLE promotions ADD COLUMN IF NOT EXISTS original_total_price NUMERIC(15,2) NULL;
		ALTER TABLE promotions ADD COLUMN IF NOT EXISTS savings_amount NUMERIC(15,2) NULL;
		ALTER TABLE promotions ADD COLUMN IF NOT EXISTS savings_percentage NUMERIC(5,2) NULL;`,
		`CREATE TABLE IF NOT EXISTS promotion_bundle_items (
			promotion_id VARCHAR(50) NOT NULL REFERENCES promotions(promotion_id) ON DELETE CASCADE,
			product_id VARCHAR(50) NOT NULL REFERENCES products(product_id) ON DELETE CASCADE,
			quantity INT NOT NULL DEFAULT 1,
			item_normal_price NUMERIC(15,2) NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (promotion_id, product_id)
		);
		CREATE INDEX IF NOT EXISTS idx_bundle_items_product ON promotion_bundle_items(product_id);`,
	}

	for _, q := range alterQueries {
		if err := DB.Exec(q).Error; err != nil {
			log.Printf("⚠️ DB Migration Exec: %s -> %v", q, err)
		}
	}
}
