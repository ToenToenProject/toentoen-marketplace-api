package meta

import (
	"strconv"
	"strings"
	"toentoen-backend/internal/constants"
	"toentoen-backend/pkg/utils"

	"github.com/gofiber/fiber/v2"
)

type MetaHandler struct {
	service MetaService
}

func NewMetaHandler(service MetaService) *MetaHandler {
	return &MetaHandler{service}
}

func (h *MetaHandler) GetCategories(c *fiber.Ctx) error {
	categories, err := h.service.GetCategories()
	if err != nil {
		return utils.SendResponse(c, fiber.StatusInternalServerError, constants.InternalServerErr, "Gagal mengambil daftar kategori", nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Berhasil mengambil daftar kategori", categories)
}

func (h *MetaHandler) GetTags(c *fiber.Ctx) error {
	raw := strings.TrimSpace(c.Query("category_id"))
	if raw == "" {
		raw = strings.TrimSpace(c.Query("category_ids"))
	}
	var categoryIDs []int64
	if raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil && id > 0 {
				categoryIDs = append(categoryIDs, id)
			}
		}
	}

	scope := c.Query("scope") // "global", "specific", or "" (all)

	tags, err := h.service.GetTagsByCategories(categoryIDs, scope)
	if err != nil {
		return utils.SendResponse(c, fiber.StatusInternalServerError, constants.InternalServerErr, "Gagal mengambil daftar tag", nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Berhasil mengambil daftar tag", tags)
}

func (h *MetaHandler) GetStoreTypes(c *fiber.Ctx) error {
	storeTypes := h.service.GetStoreTypes()
	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Berhasil mengambil tipe bisnis", storeTypes)
}

func (h *MetaHandler) GetOccupations(c *fiber.Ctx) error {
	occupations, err := h.service.GetOccupations()
	if err != nil {
		return utils.SendResponse(c, fiber.StatusInternalServerError, constants.InternalServerErr, "Gagal mengambil daftar pekerjaan", nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Berhasil mengambil daftar pekerjaan", occupations)
}

func (h *MetaHandler) GetProvinces(c *fiber.Ctx) error {
	search := c.Query("search")
	provinces, err := h.service.GetProvinces(search)
	if err != nil {
		return utils.SendResponse(c, fiber.StatusInternalServerError, constants.InternalServerErr, "Gagal mengambil daftar provinsi", nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Berhasil mengambil daftar provinsi", provinces)
}

func (h *MetaHandler) GetCities(c *fiber.Ctx) error {
	provinceCode := c.Query("province_code")
	if provinceCode == "" {
		provinceCode = c.Query("province_id")
	}
	search := c.Query("search")
	cities, err := h.service.GetCities(provinceCode, search)
	if err != nil {
		return utils.SendResponse(c, fiber.StatusInternalServerError, constants.InternalServerErr, "Gagal mengambil daftar kota/kabupaten", nil)
	}

	return utils.SendResponse(c, fiber.StatusOK, constants.Success, "Berhasil mengambil daftar kota/kabupaten", cities)
}


