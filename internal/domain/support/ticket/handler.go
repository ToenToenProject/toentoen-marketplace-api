package ticket

import (
	"strings"
	"toentoen-backend/internal/constants"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/database"
	"toentoen-backend/pkg/utils"

	"github.com/gofiber/fiber/v2"
)

type SupportTicketHandler struct {
	service SupportTicketService
}

func NewSupportTicketHandler(service SupportTicketService) *SupportTicketHandler {
	return &SupportTicketHandler{service: service}
}

// CreateTicket creates a new support ticket.
func (h *SupportTicketHandler) CreateTicket(c *fiber.Ctx) error {
	accountID, role, err := utils.GetRequesterInfo(c)
	if err != nil {
		return utils.SendResponse(c, fiber.StatusUnauthorized, constants.FailedAuth, "Sesi tidak valid", nil)
	}

	var input models.CreateTicketInput
	if err := c.BodyParser(&input); err != nil {
		return utils.SendResponse(c, fiber.StatusBadRequest, constants.FailedValidation, "Format data tidak valid", nil)
	}

	if errors := utils.ValidateStruct(&input); errors != nil {
		return utils.SendResponse(c, fiber.StatusBadRequest, constants.FailedValidation, utils.FormatValidationErrors(errors), errors)
	}

	ticketRes, errSvc := h.service.CreateTicket(accountID, role, input)
	if errSvc != nil {
		return utils.SendResponse(c, fiber.StatusBadRequest, constants.FailedValidation, errSvc.Error(), nil)
	}

	return utils.SendResponse(c, fiber.StatusCreated, constants.Success, "Tiket bantuan berhasil dikirim", ticketRes)
}

// GetMyTickets lists tickets submitted by the authenticated user.
func (h *SupportTicketHandler) GetMyTickets(c *fiber.Ctx) error {
	accountID, _, err := utils.GetRequesterInfo(c)
	if err != nil {
		return utils.SendResponse(c, fiber.StatusUnauthorized, constants.FailedAuth, "Sesi tidak valid", nil)
	}

	limit := c.QueryInt("limit", 50)
	cursor := strings.TrimSpace(c.Query("cursor", ""))

	tickets, errSvc := h.service.GetMyTickets(accountID, limit, cursor)
	if errSvc != nil {
		return utils.SendResponse(c, fiber.StatusInternalServerError, constants.InternalServerErr, errSvc.Error(), nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Daftar tiket bantuan berhasil dimuat", tickets)
}

// GetTicketDetail returns ticket details, attachments, and support replies.
func (h *SupportTicketHandler) GetTicketDetail(c *fiber.Ctx) error {
	accountID, role, err := utils.GetRequesterInfo(c)
	if err != nil {
		return utils.SendResponse(c, fiber.StatusUnauthorized, constants.FailedAuth, "Sesi tidak valid", nil)
	}

	ticketID := strings.TrimSpace(c.Params("ticket_id"))
	if ticketID == "" {
		return utils.SendResponse(c, fiber.StatusBadRequest, constants.FailedValidation, "ticket_id wajib diisi", nil)
	}

	isCS := role == "customer_service" || role == "cs" || role == "super_admin"

	detail, errSvc := h.service.GetTicketDetail(ticketID, accountID, isCS)
	if errSvc != nil {
		return utils.SendResponse(c, fiber.StatusBadRequest, constants.FailedValidation, errSvc.Error(), nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Detail tiket berhasil dimuat", detail)
}

type SupportTicketCategoryItem struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Description         string `json:"description,omitempty"`
	DefaultPriorityFlag string `json:"default_priority_flag"`
}

// GetTicketCategories returns active support ticket categories (defaults + C-Level custom categories).
func (h *SupportTicketHandler) GetTicketCategories(c *fiber.Ctx) error {
	items := []SupportTicketCategoryItem{
		{ID: "tck_cat_1", Name: "Kendala Transaksi", DefaultPriorityFlag: "YELLOW"},
		{ID: "tck_cat_2", Name: "Pesanan & Layanan", DefaultPriorityFlag: "GREEN"},
		{ID: "tck_cat_3", Name: "Akun & Keamanan", DefaultPriorityFlag: "YELLOW"},
		{ID: "tck_cat_4", Name: "Lainnya", DefaultPriorityFlag: "GREEN"},
	}

	if database.DB != nil {
		type masterRow struct {
			ID                  string  `gorm:"column:id"`
			Name                string  `gorm:"column:name"`
			Description         *string `gorm:"column:description"`
			DefaultPriorityFlag string  `gorm:"column:default_priority_flag"`
		}
		var rows []masterRow
		if err := database.DB.Table("public.master_categories").
			Select("id, name, description, default_priority_flag").
			Where("type = ? AND is_active = ?", "SUPPORT_TICKET", true).
			Order("created_at ASC").
			Find(&rows).Error; err == nil {
			for _, r := range rows {
				exists := false
				for _, it := range items {
					if strings.EqualFold(it.Name, r.Name) {
						exists = true
						break
					}
				}
				if !exists {
					desc := ""
					if r.Description != nil {
						desc = *r.Description
					}
					items = append(items, SupportTicketCategoryItem{
						ID:                  r.ID,
						Name:                r.Name,
						Description:         desc,
						DefaultPriorityFlag: r.DefaultPriorityFlag,
					})
				}
			}
		}
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Daftar kategori support ticket berhasil dimuat", items)
}


