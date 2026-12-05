package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"toentoen-backend/internal/config"
	"toentoen-backend/internal/domain/notification"
	"toentoen-backend/internal/domain/realtime"
	"toentoen-backend/internal/domain/shared/models"
	"toentoen-backend/pkg/crypto"
	"toentoen-backend/pkg/utils"

	"github.com/jackc/pgx/v5"
)

type pgCSChatNotification struct {
	MessageID  string  `json:"message_id"`
	SessionID  string  `json:"session_id"`
	SenderID   string  `json:"sender_id"`
	SenderType string  `json:"sender_type"`
	SenderName string  `json:"sender_name"`
	Content    string  `json:"content"`
	MediaURL   *string `json:"media_url"`
	IsRead     bool    `json:"is_read"`
	CreatedAt  string  `json:"created_at"`
}

// StartCSChatPGListener listens for PostgreSQL NOTIFY events on cs_chat_new_message
// so admin replies inserted by Ops API (toentoen-internal-operations) are delivered
// in real-time via WebSocket and Push Notification to mobile users.
func StartCSChatPGListener(repo SupportChatRepository, hub *realtime.Hub, notifService notification.NotificationService) {
	if config.Envs == nil {
		return
	}

	dsn := fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s port=%s sslmode=%s",
		config.Envs.DBHost,
		config.Envs.DBUser,
		config.Envs.DBPass,
		config.Envs.DBName,
		config.Envs.DBPort,
		config.Envs.DBSSLMode,
	)

	go func() {
		for {
			if err := runCSChatPGListenLoop(dsn, repo, hub, notifService); err != nil {
				log.Printf("[CSChat-PG-LISTEN] Disconnected (%v), retrying in 5s...", err)
			}
			time.Sleep(5 * time.Second)
		}
	}()
}

func runCSChatPGListenLoop(dsn string, repo SupportChatRepository, hub *realtime.Hub, notifService notification.NotificationService) error {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, "LISTEN cs_chat_new_message"); err != nil {
		return err
	}
	log.Println("[CSChat-PG-LISTEN] Listening on cs_chat_new_message")

	for {
		notif, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}

		var payload pgCSChatNotification
		if err := json.Unmarshal([]byte(notif.Payload), &payload); err != nil {
			log.Printf("[CSChat-PG-LISTEN] Invalid JSON payload: %v", err)
			continue
		}

		st := strings.ToLower(strings.TrimSpace(payload.SenderType))
		// Only forward replies inserted by Ops API ('admin' / 'agent'); 'cs' & 'user' are already handled by webapi-go.
		if st != "admin" && st != "agent" {
			continue
		}

		session, err := repo.GetSessionByID(payload.SessionID)
		if err != nil || session == nil {
			continue
		}

		decryptedContent, _ := crypto.Decrypt(payload.Content)
		decryptedContent = cleanGreetingContent(decryptedContent)
		decryptedMedia, _ := crypto.DecryptPointer(payload.MediaURL)

		createdAt := time.Now()
		if payload.CreatedAt != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, payload.CreatedAt); err == nil {
				createdAt = parsed
			} else if parsed, err := time.Parse("2006-01-02T15:04:05.999999", payload.CreatedAt); err == nil {
				createdAt = parsed
			}
		}

		msgType := "text"
		if decryptedMedia != nil && *decryptedMedia != "" {
			msgType = "image"
		}

		senderName := strings.TrimSpace(payload.SenderName)
		if senderName == "" {
			senderName = "ToenToen Support"
		}

		message := &models.CSChatMessage{
			MessageID:   payload.MessageID,
			SessionID:   payload.SessionID,
			SenderID:    payload.SenderID,
			SenderType:  "cs",
			SenderName:  senderName,
			MessageType: msgType,
			Content:     decryptedContent,
			MediaURL:    decryptedMedia,
			IsRead:      payload.IsRead,
			CreatedAt:   createdAt,
		}

		event := realtime.WSEvent{
			Type: "CS_CHAT_NEW_MESSAGE",
			Data: message,
		}

		if hub != nil && hub.IsOnline(session.AccountID) {
			hub.SendToAccount(session.AccountID, event)
		} else if notifService != nil {
			go func(accountID, sName, content, mType, sessID string) {
				body := strings.TrimSpace(content)
				if mType == "image" {
					if body != "" {
						body = utils.TruncateString(body, 100)
					} else {
						body = "Mengirim sebuah gambar"
					}
				} else if body != "" {
					body = utils.TruncateString(body, 100)
				} else {
					body = "Mengirim sebuah pesan"
				}
				pushData := map[string]string{
					"session_id":  sessID,
					"type":        "support_chat",
					"action":      "open_support_chat",
					"sender_type": "cs",
					"sender_name": sName,
					"target_type": "chat",
					"target_id":   sessID,
				}
				_ = notifService.SendPushToAccounts([]string{accountID}, sName, body, pushData)
			}(session.AccountID, senderName, decryptedContent, msgType, payload.SessionID)
		}
	}
}
