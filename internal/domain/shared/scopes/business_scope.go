package scopes

import (
	"fmt"
	"strings"
	"toentoen-backend/internal/domain/shared/models"

	"gorm.io/gorm"
)

// ApprovedBusinessScope applies the canonical public visibility filter for customer queries:
// business must be active, not deleted, and verification_status = 'approved'.
func ApprovedBusinessScope(db *gorm.DB) *gorm.DB {
	return db.Where("businesses.is_active = true AND businesses.status != 'deleted' AND businesses.verification_status = ?", models.BusinessVerificationApproved)
}

// ApprovedBusinessWhereSQL returns a SQL predicate for the given table alias (default "businesses").
func ApprovedBusinessWhereSQL(alias string) string {
	a := strings.TrimSpace(alias)
	if a == "" {
		a = "businesses"
	}
	return fmt.Sprintf("%s.is_active = true AND %s.status != 'deleted' AND %s.verification_status = '%s'",
		a, a, a, models.BusinessVerificationApproved)
}

// IsBusinessApproved returns true if a business is active, not deleted, and approved.
func IsBusinessApproved(b *models.Business) bool {
	return b != nil && b.IsActive && b.Status != "deleted" && b.VerificationStatus == models.BusinessVerificationApproved
}
