package realtime

import (
	"context"
	"encoding/json"
	"log"
	"sync"

	"github.com/redis/go-redis/v9"
)

const redisChannel = "signal_events"

// WSEvent represents the standard WebSocket payload envelope.
type WSEvent struct {
	Type string      `json:"type"`
	Data interface{} `json:"data"`
}

// MessageHandler processes incoming WebSocket messages.
type MessageHandler interface {
	HandleMessage(client *Client, msgType string, rawData json.RawMessage)
}

// incomingMessage represents a parsed incoming WebSocket payload.
type incomingMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Hub coordinates active WebSocket client sessions and broadcasts.
type Hub struct {
	// clients: map[accountID] → set of *Client
	clients     map[string]map[*Client]bool
	rooms       map[string]map[*Client]bool
	clientRooms map[*Client]map[string]bool
	mu          sync.RWMutex

	register   chan *Client
	unregister chan *Client

	rdb *redis.Client

	// Registered message handlers keyed by message type prefix.
	messageHandlers map[string]MessageHandler
	handlerMu       sync.RWMutex
}

// NewHub initializes WebSocket hub with Redis pub/sub support.
func NewHub(rdb *redis.Client) *Hub {
	return &Hub{
		clients:         make(map[string]map[*Client]bool),
		rooms:           make(map[string]map[*Client]bool),
		clientRooms:     make(map[*Client]map[string]bool),
		register:        make(chan *Client),
		unregister:      make(chan *Client),
		rdb:             rdb,
		messageHandlers: make(map[string]MessageHandler),
	}
}

// RegisterMessageHandler registers a handler for specific message types.
// Contoh: hub.RegisterMessageHandler("location", locationWSHandler)
// Handles messages for registered type prefixes.
func (h *Hub) RegisterMessageHandler(name string, handler MessageHandler) {
	h.handlerMu.Lock()
	defer h.handlerMu.Unlock()
	h.messageHandlers[name] = handler
	log.Printf("📡 WS message handler registered: %s", name)
}

// HandleIncomingMessage routes incoming WebSocket client messages to matching handlers.
func (h *Hub) HandleIncomingMessage(client *Client, rawMsg []byte) {
	var msg incomingMessage
	if err := json.Unmarshal(rawMsg, &msg); err != nil {
		log.Printf("⚠️ WS: invalid message format from %s: %v", client.AccountID, err)
		return
	}

	if msg.Type == "" {
		return
	}

	if msg.Type == "subscribe" || msg.Type == "unsubscribe" {
		h.handleRoomSubscription(client, msg.Type, msg.Data)
		return
	}

	// Route pesan berdasarkan tipe
	h.handlerMu.RLock()
	defer h.handlerMu.RUnlock()

	// Route to handlers registered for message type prefix.
	for _, handler := range h.messageHandlers {
		handler.HandleMessage(client, msg.Type, msg.Data)
	}
}

// Run menjalankan event loop Hub. Harus dipanggil di goroutine terpisah.
func (h *Hub) Run() {
	// Jalankan Redis subscriber di goroutine terpisah
	go h.subscribeRedis()

	for {
		select {
		case client := <-h.register:
			h.mu.Lock()
			if h.clients[client.AccountID] == nil {
				h.clients[client.AccountID] = make(map[*Client]bool)
			}
			// Cap concurrent WebSocket connections per account to 5.
			if len(h.clients[client.AccountID]) >= 5 {
				for oldest := range h.clients[client.AccountID] {
					delete(h.clients[client.AccountID], oldest)
					close(oldest.Send)
					_ = oldest.Conn.Close()
					break
				}
			}
			h.clients[client.AccountID][client] = true
			h.mu.Unlock()
			log.Printf("🟢 WS connected: %s (total connections for user: %d)", client.AccountID, len(h.clients[client.AccountID]))

		case client := <-h.unregister:
			h.mu.Lock()
			if conns, ok := h.clients[client.AccountID]; ok {
				if _, exists := conns[client]; exists {
					delete(conns, client)
					close(client.Send)
					if len(conns) == 0 {
						delete(h.clients, client.AccountID)
					}
				}
			}
			if joined, ok := h.clientRooms[client]; ok {
				for room := range joined {
					if members, exists := h.rooms[room]; exists {
						delete(members, client)
						if len(members) == 0 {
							delete(h.rooms, room)
						}
					}
				}
				delete(h.clientRooms, client)
			}
			h.mu.Unlock()
			log.Printf("🔴 WS disconnected: %s", client.AccountID)
		}
	}
}

// redisMessage wraps broadcast payloads dispatched over Redis Pub/Sub.
type redisMessage struct {
	TargetIDs []string `json:"target_ids,omitempty"` // Daftar account_id tujuan
	Room      string   `json:"room,omitempty"`       // Nama room/topic (e.g. post:PST-123, business:BUS-456)
	Event     WSEvent  `json:"event"`
}

// subscribeRedis subscribes to broadcast channels on Redis Pub/Sub.
func (h *Hub) subscribeRedis() {
	if h.rdb == nil {
		log.Println("⚠️ Redis tidak tersedia, Pub/Sub dinonaktifkan")
		return
	}

	ctx := context.Background()
	sub := h.rdb.Subscribe(ctx, redisChannel)
	defer sub.Close()

	log.Println("📡 Redis Pub/Sub subscriber aktif pada channel:", redisChannel)

	ch := sub.Channel()
	for msg := range ch {
		var rm redisMessage
		if err := json.Unmarshal([]byte(msg.Payload), &rm); err != nil {
			log.Printf("⚠️ Gagal decode Redis message: %v", err)
			continue
		}

		if rm.Room != "" {
			h.deliverToRoom(rm.Room, rm.Event)
		}
		if len(rm.TargetIDs) > 0 {
			h.deliverToLocal(rm.TargetIDs, rm.Event)
		}
	}
}

// publishToRedis broadcasts events across multi-instance nodes via Redis pub/sub.
func (h *Hub) publishToRedis(targetIDs []string, event WSEvent) {
	if h.rdb == nil {
		// Fallback: deliver locally when Redis is unavailable.
		h.deliverToLocal(targetIDs, event)
		return
	}

	rm := redisMessage{
		TargetIDs: targetIDs,
		Event:     event,
	}

	data, err := json.Marshal(rm)
	if err != nil {
		log.Printf("⚠️ Gagal marshal Redis message: %v", err)
		return
	}

	if err := h.rdb.Publish(context.Background(), redisChannel, data).Err(); err != nil {
		log.Printf("⚠️ Gagal publish ke Redis: %v, fallback ke lokal", err)
		h.deliverToLocal(targetIDs, event)
	}
}

// deliverToLocal delivers events to clients connected to this node.
func (h *Hub) deliverToLocal(targetIDs []string, event WSEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	for _, id := range targetIDs {
		if conns, ok := h.clients[id]; ok {
			for client := range conns {
				safeSend(client.Send, data)
			}
		}
	}
}

// safeSend delivers event payload safely, recovering if peer disconnected.
func safeSend(ch chan []byte, data []byte) {
	defer func() {
		_ = recover()
	}()
	select {
	case ch <- data:
	default:
		// Drop event if client buffer is full to prevent blocking.
	}
}

// ================================================================
// Public API invoked by domain services.
// ================================================================

// SendToUser mengirimkan event ke satu user tertentu
func (h *Hub) SendToUser(accountID string, event WSEvent) {
	h.publishToRedis([]string{accountID}, event)
}

// SendToAccount is an alias for SendToUser.
func (h *Hub) SendToAccount(accountID string, event WSEvent) {
	h.SendToUser(accountID, event)
}

// BroadcastToUsers mengirimkan event ke banyak user sekaligus
func (h *Hub) BroadcastToUsers(accountIDs []string, event WSEvent) {
	if len(accountIDs) == 0 {
		return
	}
	h.publishToRedis(accountIDs, event)
}

// BroadcastToRole delivers events to all active users matching a role.
func (h *Hub) BroadcastToRole(role string, event WSEvent) {
	h.mu.RLock()
	var targetIDs []string
	for id, conns := range h.clients {
		for client := range conns {
			if client.Role == role {
				targetIDs = append(targetIDs, id)
				break
			}
		}
	}
	h.mu.RUnlock()

	if len(targetIDs) > 0 {
		h.publishToRedis(targetIDs, event)
	}
}

// IsOnline mengecek apakah user sedang terkoneksi via WebSocket
func (h *Hub) IsOnline(accountID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	conns, ok := h.clients[accountID]
	return ok && len(conns) > 0
}

type roomSubscriptionPayload struct {
	Room  string   `json:"room"`
	Rooms []string `json:"rooms"`
}

func (h *Hub) handleRoomSubscription(client *Client, action string, raw json.RawMessage) {
	var payload roomSubscriptionPayload
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &payload)
	}
	rooms := make([]string, 0, len(payload.Rooms)+1)
	if payload.Room != "" {
		rooms = append(rooms, payload.Room)
	}
	rooms = append(rooms, payload.Rooms...)
	if len(rooms) == 0 {
		return
	}

	if action == "subscribe" {
		h.Subscribe(client, rooms...)
		if data, err := json.Marshal(WSEvent{Type: "subscribed", Data: map[string]interface{}{"rooms": rooms}}); err == nil {
			safeSend(client.Send, data)
		}
		return
	}

	h.Unsubscribe(client, rooms...)
	if data, err := json.Marshal(WSEvent{Type: "unsubscribed", Data: map[string]interface{}{"rooms": rooms}}); err == nil {
		safeSend(client.Send, data)
	}
}

// Subscribe adds a client connection to one or more topic rooms (e.g. "post:PST-123", "business:BUS-456").
func (h *Hub) Subscribe(client *Client, rooms ...string) {
	if client == nil || len(rooms) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.clientRooms[client] == nil {
		h.clientRooms[client] = make(map[string]bool)
	}
	for _, r := range rooms {
		if r == "" || len(h.clientRooms[client]) >= 50 {
			continue
		}
		if h.rooms[r] == nil {
			h.rooms[r] = make(map[*Client]bool)
		}
		h.rooms[r][client] = true
		h.clientRooms[client][r] = true
	}
}

// Unsubscribe removes a client connection from one or more topic rooms.
func (h *Hub) Unsubscribe(client *Client, rooms ...string) {
	if client == nil || len(rooms) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, r := range rooms {
		if r == "" {
			continue
		}
		if members, ok := h.rooms[r]; ok {
			delete(members, client)
			if len(members) == 0 {
				delete(h.rooms, r)
			}
		}
		if joined, ok := h.clientRooms[client]; ok {
			delete(joined, r)
		}
	}
}

// BroadcastToRoom sends an event to all clients currently subscribed to a room.
func (h *Hub) BroadcastToRoom(room string, event WSEvent) {
	if h == nil || room == "" {
		return
	}
	if h.rdb == nil {
		h.deliverToRoom(room, event)
		return
	}

	rm := redisMessage{
		Room:  room,
		Event: event,
	}
	data, err := json.Marshal(rm)
	if err != nil {
		return
	}
	if err := h.rdb.Publish(context.Background(), redisChannel, data).Err(); err != nil {
		h.deliverToRoom(room, event)
	}
}

func (h *Hub) deliverToRoom(room string, event WSEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()

	if members, ok := h.rooms[room]; ok {
		for client := range members {
			safeSend(client.Send, data)
		}
	}
}

