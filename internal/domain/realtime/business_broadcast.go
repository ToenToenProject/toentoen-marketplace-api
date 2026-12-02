package realtime

import (
	"strings"

	"gorm.io/gorm"
)

// BroadcastToBusinessTeam delivers a WebSocket event to the business owner and all active business admins.
func BroadcastToBusinessTeam(db *gorm.DB, hub *Hub, businessID string, event WSEvent) {
	if hub == nil || db == nil || strings.TrimSpace(businessID) == "" {
		return
	}

	seen := make(map[string]struct{})
	recipients := make([]string, 0, 4)

	var ownerID string
	if err := db.Table("businesses").Select("account_id").Where("business_id = ?", businessID).Scan(&ownerID).Error; err == nil {
		if id := strings.TrimSpace(ownerID); id != "" {
			seen[id] = struct{}{}
			recipients = append(recipients, id)
		}
	}

	var adminIDs []string
	if err := db.Table("business_admin_assignments").
		Where("business_id = ? AND status IN ('active', 'scheduled_for_deletion')", businessID).
		Pluck("admin_id", &adminIDs).Error; err == nil {
		for _, id := range adminIDs {
			clean := strings.TrimSpace(id)
			if clean == "" {
				continue
			}
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				recipients = append(recipients, clean)
			}
		}
	}

	if len(recipients) > 0 {
		hub.BroadcastToUsers(recipients, event)
	}
}
