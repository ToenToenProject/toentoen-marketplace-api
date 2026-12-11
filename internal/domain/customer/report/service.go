package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"toentoen-backend/internal/domain/notification"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/database"
	"toentoen-backend/pkg/utils"
)

// Request payload struct legacy
type SubmitReportRequest struct {
	Reason       string   `json:"reason"`
	Description  *string  `json:"description"`
	EvidenceURLs []string `json:"evidence_urls"`
}

type Service interface {
	SubmitReport(accountID, businessID string, req SubmitReportRequest) error
	CreateUniversalReport(accountID string, input models.CreateReportInput) error
	GetReports(filter models.ReportFilterQuery) ([]models.ReportResponse, int64, error)
	GetUserReports(accountID string, page, limit int) ([]models.ReportResponse, int64, error)
	GetReportDetail(reportID string) (*models.ReportResponse, error)
	DeleteReport(reportID, requesterAccountID, role string) error
	UpdateReportStatus(reportID string, input models.UpdateReportStatusInput, resolvedBy string) error
}

type service struct {
	repo         Repository
	notifService notification.NotificationService
}

func NewService(r Repository, notifService notification.NotificationService) Service {
	return &service{
		repo:         r,
		notifService: notifService,
	}
}

func (s *service) SubmitReport(accountID, businessID string, req SubmitReportRequest) error {
	exists, err := s.repo.CheckBusinessExists(businessID)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("bisnis tidak ditemukan")
	}

	if req.Reason == "" {
		return errors.New("alasan laporan wajib diisi")
	}

	if req.Reason == "Other" && (req.Description == nil || *req.Description == "") {
		return errors.New("deskripsi wajib diisi ketika alasan adalah 'Lainnya'")
	}

	var evidences []models.BusinessReportEvidence
	for _, url := range req.EvidenceURLs {
		if url != "" {
			evidences = append(evidences, models.BusinessReportEvidence{
				FileURL: url,
			})
		}
	}

	report := models.BusinessReport{
		AccountID:   accountID,
		BusinessID:  businessID,
		Reason:      req.Reason,
		Description: req.Description,
		Status:      "pending",
		Evidence:    evidences,
	}

	return s.repo.CreateReport(&report)
}

func normalizeReasonAndPriority(rawReason string) (string, string) {
	clean := strings.TrimSpace(rawReason)
	lower := strings.ToLower(clean)

	switch {
	case strings.Contains(lower, "scam") || strings.Contains(lower, "sham"):
		return clean, "high"
	case strings.Contains(lower, "fake") || strings.Contains(lower, "fraud"):
		return "Fake or fraudulent post", "high"
	case strings.Contains(lower, "inaccurate") || strings.Contains(lower, "innacurate"):
		return "Inaccurate posts information", "medium"
	case strings.Contains(lower, "policy") || strings.Contains(lower, "violation"):
		return "Policy violation", "high"
	case strings.Contains(lower, "spam") || strings.Contains(lower, "misleading"):
		return "Spam or misleading information", "medium"
	case strings.Contains(lower, "other") || lower == "lainnya":
		return "Other", "low"
	default:
		return clean, "medium"
	}
}

func captureTargetSnapshot(targetType, targetID string) *string {
	if database.DB == nil || targetID == "" {
		return nil
	}
	snap := map[string]interface{}{
		"target_type": targetType,
		"target_id":   targetID,
	}
	upperID := strings.ToUpper(targetID)

	switch {
	case targetType == "business" || strings.HasPrefix(upperID, "BUS"):
		var row struct {
			BusinessID      string  `gorm:"column:business_id"`
			AccountID       string  `gorm:"column:account_id"`
			BusinessName    string  `gorm:"column:business_name"`
			Handle          *string `gorm:"column:handle"`
			LogoURL         *string `gorm:"column:logo_url"`
			BusinessDetails *string `gorm:"column:business_details"`
			City            *string `gorm:"column:city"`
			AddressDetail   *string `gorm:"column:address_detail"`
			Status          *string `gorm:"column:status"`
		}
		if err := database.DB.Raw(`SELECT business_id, account_id, business_name, handle, logo_url, business_details, city, address_detail, status FROM public.businesses WHERE business_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.BusinessID != "" {
			snap["source_table"] = "businesses"
			snap["owner_account_id"] = row.AccountID
			snap["title"] = row.BusinessName
			snap["content"] = row.BusinessDetails
			snap["handle"] = row.Handle
			snap["city"] = row.City
			snap["address"] = row.AddressDetail
			snap["status"] = row.Status
			if row.LogoURL != nil && *row.LogoURL != "" {
				snap["media_urls"] = []string{*row.LogoURL}
			}
		}
	case targetType == "product" || strings.HasPrefix(upperID, "PRD"):
		var row struct {
			ProductID          string   `gorm:"column:product_id"`
			BusinessID         string   `gorm:"column:business_id"`
			BusinessName       *string  `gorm:"column:business_name"`
			OwnerAccountID     *string  `gorm:"column:owner_account_id"`
			ProductName        string   `gorm:"column:product_name"`
			ProductDescription *string  `gorm:"column:product_description"`
			Price              *float64 `gorm:"column:price"`
			ProductImages      *string  `gorm:"column:product_images"`
		}
		if err := database.DB.Raw(`SELECT p.product_id, p.business_id, b.business_name, b.account_id AS owner_account_id, p.product_name, p.product_description, p.price, p.product_images::text AS product_images FROM public.products p LEFT JOIN public.businesses b ON b.business_id = p.business_id WHERE p.product_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.ProductID != "" {
			snap["source_table"] = "products"
			snap["owner_account_id"] = row.OwnerAccountID
			snap["business_id"] = row.BusinessID
			snap["title"] = row.ProductName
			snap["content"] = row.ProductDescription
			snap["price"] = row.Price
			snap["raw_media"] = row.ProductImages
			snap["parent_type"] = "business"
			snap["parent_id"] = row.BusinessID
			snap["parent_title"] = row.BusinessName
		}
	case targetType == "post" || strings.HasPrefix(upperID, "PST"):
		var row struct {
			PostID         string  `gorm:"column:post_id"`
			BusinessID     string  `gorm:"column:business_id"`
			BusinessName   *string `gorm:"column:business_name"`
			OwnerAccountID *string `gorm:"column:owner_account_id"`
			Content        *string `gorm:"column:content"`
			Images         *string `gorm:"column:images"`
			VideoURL       *string `gorm:"column:video_url"`
		}
		if err := database.DB.Raw(`SELECT bp.post_id, bp.business_id, b.business_name, b.account_id AS owner_account_id, bp.content, bp.images::text AS images, bp.video_url FROM public.business_posts bp LEFT JOIN public.businesses b ON b.business_id = bp.business_id WHERE bp.post_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.PostID != "" {
			snap["source_table"] = "business_posts"
			snap["owner_account_id"] = row.OwnerAccountID
			snap["business_id"] = row.BusinessID
			snap["content"] = row.Content
			snap["raw_media"] = row.Images
			snap["video_url"] = row.VideoURL
			snap["parent_type"] = "business"
			snap["parent_id"] = row.BusinessID
			snap["parent_title"] = row.BusinessName
		}
	case targetType == "review":
		if strings.HasPrefix(upperID, "PRV") {
			var row struct {
				ReviewID     string  `gorm:"column:review_id"`
				AccountID    string  `gorm:"column:account_id"`
				ProductID    string  `gorm:"column:product_id"`
				BusinessID   string  `gorm:"column:business_id"`
				ProductName  *string `gorm:"column:product_name"`
				BusinessName *string `gorm:"column:business_name"`
				Rating       *int    `gorm:"column:rating"`
				Comment      *string `gorm:"column:comment"`
				ReviewImages *string `gorm:"column:review_images"`
				ReviewVideo  *string `gorm:"column:review_video"`
			}
			if err := database.DB.Raw(`SELECT pr.review_id, pr.account_id, pr.product_id, pr.business_id, p.product_name, b.business_name, pr.rating, pr.comment, pr.review_images::text AS review_images, pr.review_video FROM public.product_reviews pr LEFT JOIN public.products p ON p.product_id = pr.product_id LEFT JOIN public.businesses b ON b.business_id = pr.business_id WHERE pr.review_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.ReviewID != "" {
				snap["source_table"] = "product_reviews"
				snap["owner_account_id"] = row.AccountID
				snap["business_id"] = row.BusinessID
				snap["rating"] = row.Rating
				snap["content"] = row.Comment
				snap["raw_media"] = row.ReviewImages
				snap["video_url"] = row.ReviewVideo
				snap["parent_type"] = "product"
				snap["parent_id"] = row.ProductID
				snap["parent_title"] = row.ProductName
				snap["parent_subtitle"] = row.BusinessName
			}
		} else {
			var row struct {
				ReviewID     string  `gorm:"column:review_id"`
				AccountID    string  `gorm:"column:account_id"`
				BusinessID   string  `gorm:"column:business_id"`
				BusinessName *string `gorm:"column:business_name"`
				Rating       *int    `gorm:"column:rating"`
				Comment      *string `gorm:"column:comment"`
				ReviewImages *string `gorm:"column:review_images"`
				ReviewVideo  *string `gorm:"column:review_video"`
			}
			if err := database.DB.Raw(`SELECT rv.review_id, rv.account_id, rv.business_id, b.business_name, rv.rating, rv.comment, rv.review_images::text AS review_images, rv.review_video FROM public.reviews rv LEFT JOIN public.businesses b ON b.business_id = rv.business_id WHERE rv.review_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.ReviewID != "" {
				snap["source_table"] = "reviews"
				snap["owner_account_id"] = row.AccountID
				snap["business_id"] = row.BusinessID
				snap["rating"] = row.Rating
				snap["content"] = row.Comment
				snap["raw_media"] = row.ReviewImages
				snap["video_url"] = row.ReviewVideo
				snap["parent_type"] = "business"
				snap["parent_id"] = row.BusinessID
				snap["parent_title"] = row.BusinessName
			}
		}
	case targetType == "comment":
		switch {
		case strings.HasPrefix(upperID, "PCM"):
			var row struct {
				CommentID   string  `gorm:"column:comment_id"`
				AccountID   string  `gorm:"column:account_id"`
				ProductID   string  `gorm:"column:product_id"`
				BusinessID  string  `gorm:"column:business_id"`
				ProductName *string `gorm:"column:product_name"`
				Content     *string `gorm:"column:content"`
				MediaURLs   *string `gorm:"column:media_urls"`
			}
			if err := database.DB.Raw(`SELECT c.comment_id, c.account_id, c.product_id, c.business_id, p.product_name, c.content, c.media_urls::text AS media_urls FROM public.product_comments c LEFT JOIN public.products p ON p.product_id = c.product_id WHERE c.comment_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.CommentID != "" {
				snap["source_table"] = "product_comments"
				snap["owner_account_id"] = row.AccountID
				snap["business_id"] = row.BusinessID
				snap["content"] = row.Content
				snap["raw_media"] = row.MediaURLs
				snap["parent_type"] = "product"
				snap["parent_id"] = row.ProductID
				snap["parent_title"] = row.ProductName
			}
		case strings.HasPrefix(upperID, "PRC"):
			var row struct {
				CommentID   string  `gorm:"column:comment_id"`
				AccountID   string  `gorm:"column:account_id"`
				ReviewID    string  `gorm:"column:review_id"`
				Content     *string `gorm:"column:content"`
				ReviewText  *string `gorm:"column:review_text"`
				ProductName *string `gorm:"column:product_name"`
			}
			if err := database.DB.Raw(`SELECT c.comment_id, c.account_id, c.review_id, c.content, pr.comment AS review_text, p.product_name FROM public.product_review_comments c LEFT JOIN public.product_reviews pr ON pr.review_id = c.review_id LEFT JOIN public.products p ON p.product_id = pr.product_id WHERE c.comment_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.CommentID != "" {
				snap["source_table"] = "product_review_comments"
				snap["owner_account_id"] = row.AccountID
				snap["content"] = row.Content
				snap["parent_type"] = "product_review"
				snap["parent_id"] = row.ReviewID
				snap["parent_title"] = row.ProductName
				snap["parent_preview"] = row.ReviewText
			}
		case strings.HasPrefix(upperID, "RVC"):
			var row struct {
				CommentID    string  `gorm:"column:comment_id"`
				AccountID    string  `gorm:"column:account_id"`
				ReviewID     string  `gorm:"column:review_id"`
				BusinessID   string  `gorm:"column:business_id"`
				Content      *string `gorm:"column:content"`
				ReviewText   *string `gorm:"column:review_text"`
				BusinessName *string `gorm:"column:business_name"`
			}
			if err := database.DB.Raw(`SELECT c.comment_id, c.account_id, c.review_id, c.business_id, c.content, rv.comment AS review_text, b.business_name FROM public.business_review_comments c LEFT JOIN public.reviews rv ON rv.review_id = c.review_id LEFT JOIN public.businesses b ON b.business_id = c.business_id WHERE c.comment_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.CommentID != "" {
				snap["source_table"] = "business_review_comments"
				snap["owner_account_id"] = row.AccountID
				snap["business_id"] = row.BusinessID
				snap["content"] = row.Content
				snap["parent_type"] = "business_review"
				snap["parent_id"] = row.ReviewID
				snap["parent_title"] = row.BusinessName
				snap["parent_preview"] = row.ReviewText
			}
		default:
			var row struct {
				CommentID    string  `gorm:"column:comment_id"`
				AccountID    string  `gorm:"column:account_id"`
				PostID       string  `gorm:"column:post_id"`
				BusinessID   string  `gorm:"column:business_id"`
				Content      *string `gorm:"column:content"`
				PostContent  *string `gorm:"column:post_content"`
				BusinessName *string `gorm:"column:business_name"`
			}
			if err := database.DB.Raw(`SELECT c.comment_id, c.account_id, c.post_id, c.business_id, c.content, bp.content AS post_content, b.business_name FROM public.business_post_comments c LEFT JOIN public.business_posts bp ON bp.post_id = c.post_id LEFT JOIN public.businesses b ON b.business_id = c.business_id WHERE c.comment_id = ? LIMIT 1`, targetID).Scan(&row).Error; err == nil && row.CommentID != "" {
				snap["source_table"] = "business_post_comments"
				snap["owner_account_id"] = row.AccountID
				snap["business_id"] = row.BusinessID
				snap["content"] = row.Content
				snap["parent_type"] = "post"
				snap["parent_id"] = row.PostID
				snap["parent_title"] = row.BusinessName
				snap["parent_preview"] = row.PostContent
			}
		}
	}

	b, err := json.Marshal(snap)
	if err != nil {
		return nil
	}
	s := string(b)
	return &s
}

func (s *service) CreateUniversalReport(accountID string, input models.CreateReportInput) error {
	accountID = strings.TrimSpace(accountID)
	targetID := strings.TrimSpace(input.TargetID)
	if targetID == "" {
		return errors.New("target_id wajib diisi")
	}

	targetType := strings.ToLower(strings.TrimSpace(input.TargetType))
	if targetType == "" {
		upperID := strings.ToUpper(targetID)
		if strings.HasPrefix(upperID, "REV") || strings.HasPrefix(upperID, "PRV") {
			targetType = "review"
		} else if strings.HasPrefix(upperID, "CMT") || strings.HasPrefix(upperID, "PRC") || strings.HasPrefix(upperID, "PCM") || strings.HasPrefix(upperID, "RVC") {
			targetType = "comment"
		} else if strings.HasPrefix(upperID, "PST") {
			targetType = "post"
		} else if strings.HasPrefix(upperID, "PRD") {
			targetType = "product"
		} else if strings.HasPrefix(upperID, "BUS") {
			targetType = "business"
		} else {
			targetType = "other"
		}
	}

	// Prevent duplicate reports on the same target by the same account.
	hasReported, errReported := s.repo.HasUserReportedTarget(accountID, targetID)
	if errReported == nil && hasReported {
		return errors.New("Anda sudah pernah melaporkan konten ini sebelumnya")
	}

	// Validate target resource exists.
	exists, err := s.repo.CheckTargetExists(targetType, targetID)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("target yang ingin dilaporkan tidak ditemukan")
	}

	if strings.TrimSpace(input.Reason) == "" {
		return errors.New("alasan pelaporan (reason) wajib diisi")
	}

	standardReason, priority := normalizeReasonAndPriority(input.Reason)
	if standardReason == "Other" && (input.Description == nil || strings.TrimSpace(*input.Description) == "") {
		return errors.New("deskripsi wajib diisi ketika memilih alasan 'Other'")
	}

	evidenceList := input.Evidence
	if evidenceList == nil {
		evidenceList = []string{}
	}

	snapshotJSON := captureTargetSnapshot(targetType, targetID)

	report := &models.Report{
		ReportID:       utils.GenerateUUID("RPT"),
		AccountID:      accountID,
		TargetType:     targetType,
		TargetID:       targetID,
		Reason:         standardReason,
		Description:    input.Description,
		Evidence:       evidenceList,
		TargetSnapshot: snapshotJSON,
		Status:         "pending",
		Priority:       priority,
	}

	return s.repo.CreateUniversalReport(report)
}

func (s *service) toReportResponse(r models.Report) models.ReportResponse {
	reporterName := "Pengguna"
	var reporterAvatar *string
	if r.Account != nil {
		reporterName = strings.TrimSpace(r.Account.FirstName + " " + r.Account.LastName)
		if reporterName == "" {
			reporterName = "Pengguna"
		}
		reporterAvatar = r.Account.ProfilePictureUrl
	}

	evidences := r.Evidence
	if evidences == nil {
		evidences = []string{}
	}

	priority := r.Priority
	if priority == "" {
		priority = "medium"
	}

	return models.ReportResponse{
		ReportID:       r.ReportID,
		AccountID:      r.AccountID,
		ReporterName:   reporterName,
		ReporterAvatar: reporterAvatar,
		TargetType:     r.TargetType,
		TargetID:       r.TargetID,
		Reason:         r.Reason,
		Description:    r.Description,
		Evidence:       evidences,
		Status:         r.Status,
		Priority:       priority,
		AdminNote:      r.AdminNote,
		ResolvedAt:     r.ResolvedAt,
		ResolvedBy:     r.ResolvedBy,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

func (s *service) GetReports(filter models.ReportFilterQuery) ([]models.ReportResponse, int64, error) {
	reports, total, err := s.repo.GetReportsPaginated(filter)
	if err != nil {
		return nil, 0, err
	}

	responses := make([]models.ReportResponse, 0, len(reports))
	for _, r := range reports {
		responses = append(responses, s.toReportResponse(r))
	}
	return responses, total, nil
}

func (s *service) GetUserReports(accountID string, page, limit int) ([]models.ReportResponse, int64, error) {
	reports, total, err := s.repo.GetUserReports(accountID, page, limit)
	if err != nil {
		return nil, 0, err
	}

	responses := make([]models.ReportResponse, 0, len(reports))
	for _, r := range reports {
		responses = append(responses, s.toReportResponse(r))
	}
	return responses, total, nil
}

func (s *service) GetReportDetail(reportID string) (*models.ReportResponse, error) {
	report, err := s.repo.GetReportByID(reportID)
	if err != nil {
		return nil, errors.New("laporan tidak ditemukan")
	}

	resp := s.toReportResponse(*report)
	return &resp, nil
}

func (s *service) DeleteReport(reportID, requesterAccountID, role string) error {
	report, err := s.repo.GetReportByID(reportID)
	if err != nil {
		return errors.New("laporan tidak ditemukan")
	}

	isOwner := strings.EqualFold(strings.TrimSpace(report.AccountID), strings.TrimSpace(requesterAccountID))
	isAdmin := strings.EqualFold(role, "platform_admin") || strings.EqualFold(role, "super_admin") ||
		strings.EqualFold(role, "admin") || strings.EqualFold(role, "superadmin")

	if !isOwner && !isAdmin {
		return errors.New("tidak memiliki izin untuk menghapus laporan ini")
	}

	return s.repo.DeleteReport(reportID)
}

func (s *service) UpdateReportStatus(reportID string, input models.UpdateReportStatusInput, resolvedBy string) error {
	report, err := s.repo.GetReportByID(reportID)
	if err != nil {
		return errors.New("laporan tidak ditemukan")
	}

	validStatuses := map[string]bool{
		"pending":   true,
		"in_review": true,
		"resolved":  true,
		"rejected":  true,
		"dismissed": true,
	}

	cleanStatus := strings.ToLower(strings.TrimSpace(input.Status))
	if !validStatuses[cleanStatus] {
		return errors.New("status laporan tidak valid (pending, in_review, resolved, rejected, dismissed)")
	}

	adminNote := ""
	if input.AdminNote != nil {
		adminNote = *input.AdminNote
	}

	if err := s.repo.UpdateReportResolution(reportID, cleanStatus, adminNote, resolvedBy); err != nil {
		return err
	}

	// Execute content takedown when report is marked resolved or deletion action is specified.
	if cleanStatus == "resolved" {
		shouldDelete := true
		if input.Action != nil && *input.Action == "none" {
			shouldDelete = false
		}
		if shouldDelete {
			_ = s.repo.TakedownTargetContent(report.TargetType, report.TargetID)
		}
	}

	if s.notifService != nil && report.AccountID != "" {
		go func() {
			notifData := map[string]interface{}{
				"report_id":   reportID,
				"target_type": report.TargetType,
				"target_id":   report.TargetID,
				"status":      cleanStatus,
			}

			if cleanStatus == "resolved" {
				s.notifService.SendNotification(
					[]string{report.AccountID},
					resolvedBy,
					"report_resolved",
					reportID,
					"Laporan Anda Telah Ditindaklanjuti",
					fmt.Sprintf("Terima kasih atas kontribusi Anda. Konten yang Anda laporkan (%s) telah kami tindaklanjuti dan dihapus sesuai Pedoman Komunitas.", report.TargetID),
					notifData,
					nil,
				)
			} else if cleanStatus == "rejected" || cleanStatus == "dismissed" {
				s.notifService.SendNotification(
					[]string{report.AccountID},
					resolvedBy,
					"report_rejected",
					reportID,
					"Laporan Anda Selesai Ditinjau",
					fmt.Sprintf("Kami telah memeriksa konten yang Anda laporkan (%s). Saat ini kami tidak menemukan pelanggaran Pedoman Komunitas.", report.TargetID),
					notifData,
					nil,
				)
			}
		}()
	}

	return nil
}
