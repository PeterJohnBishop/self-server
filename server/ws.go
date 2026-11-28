package server

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type EventMessage struct {
	Type    string          `json:"type"`
	Sender  string          `json:"sender"`
	Target  string          `json:"target,omitempty"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type ClientHub struct {
	sync.RWMutex
	clients map[string]*websocket.Conn
}

var hub = ClientHub{
	clients: make(map[string]*websocket.Conn),
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return false
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		host := u.Hostname()
		return host == "localhost" || host == "127.0.0.1" || host == "peterjbishop.dev" || strings.HasSuffix(host, ".peterjbishop.dev")
	},
}

func AddWebsocket(r *gin.Engine) {
	r.GET("/", homeHandler)
	r.GET("/ws", handleConnections)
}

func handleConnections(c *gin.Context) {
	// Pass c.Writer and c.Request to the Gorilla upgrader
	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("Failed to upgrade connection: %v", err)
		return
	}

	var deviceName string

	defer func() {
		if deviceName != "" {
			hub.Lock()
			delete(hub.clients, deviceName)
			activeCount := len(hub.clients)
			hub.Unlock()

			log.Printf("Device disconnected: %s. Total active devices: %d", deviceName, activeCount)

			broadcast(EventMessage{
				Type:    "disconnect",
				Sender:  deviceName,
				Message: "Device went offline",
			}, "")
		}
		ws.Close()
	}()

	for {
		var msg EventMessage

		err := ws.ReadJSON(&msg)
		if err != nil {
			log.Printf("Read error or disconnect: %v", err)
			break
		}

		if msg.Type == "connect" {
			deviceName = msg.Sender
			hub.Lock()
			hub.clients[deviceName] = ws
			activeCount := len(hub.clients)
			hub.Unlock()

			log.Printf("🟢 Device registered: %s. Total active devices: %d", deviceName, activeCount)

			broadcast(msg, deviceName)
			continue
		}

		if msg.Target != "" {
			// Targeted 1-to-1 routing (Offers, Answers, Candidates)
			hub.RLock()
			targetConn, exists := hub.clients[msg.Target]
			hub.RUnlock()

			if exists {
				err := targetConn.WriteJSON(msg)
				if err != nil {
					log.Printf("Error routing message to %s: %v", msg.Target, err)
				}
			} else {
				log.Printf("Warning: Target '%s' not found for message type '%s'", msg.Target, msg.Type)
			}
		} else {
			broadcast(msg, deviceName)
		}
	}
}

func broadcast(msg EventMessage, senderName string) {
	hub.RLock()
	defer hub.RUnlock()

	for name, client := range hub.clients {
		if name != senderName {
			err := client.WriteJSON(msg)
			if err != nil {
				log.Printf("Error broadcasting to %s: %v", name, err)
				client.Close()
			}
		}
	}
}

// homeHandler simplified using Gin's c.JSON helper
func homeHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"Status":  "Active",
		"Message": "Websocket server is running and ready to accept connections.",
	})
}
