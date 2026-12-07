package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

type socketCommand struct {
	Subscribe   string `json:"subscribe"`
	Unsubscribe string `json:"unsubscribe"`
}

var socketTopics = [...]string{"tasks", "sysInfo", "downloads"}

func (s *Server) webSocket(c *gin.Context) {
	stored, err := s.expectedToken(c)
	if err != nil || stored == "" {
		c.JSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized, Data: nil})
		return
	}
	var protocol string
	for _, value := range c.Request.Header.Values("Sec-WebSocket-Protocol") {
		for offered := range strings.SplitSeq(value, ",") {
			offered = strings.TrimSpace(offered)
			decoded, err := base64.RawURLEncoding.DecodeString(offered)
			if err == nil && subtle.ConstantTimeCompare(decoded, []byte(stored)) == 1 {
				protocol = offered
				break
			}
		}
		if protocol != "" {
			break
		}
	}
	if protocol == "" && subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte(stored)) != 1 {
		c.JSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized, Data: nil})
		return
	}
	options := &websocket.AcceptOptions{}
	if protocol != "" {
		options.Subprotocols = []string{protocol}
	}
	conn, err := websocket.Accept(c.Writer, c.Request, options)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1024)

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	commands := make(chan socketCommand)
	go readSocketCommands(ctx, conn, commands)

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()
	subscriptions := make(map[string][]byte, len(socketTopics))
	send := func(topic string) error {
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		value, err := s.socketSnapshot(deadline, topic)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Warn("load WebSocket snapshot", "topic", topic, "error", err)
			}
			return nil
		}
		payload, err := json.Marshal(map[string]any{topic: value})
		if err != nil {
			return err
		}
		if bytes.Equal(subscriptions[topic], payload) {
			return nil
		}
		if err := conn.Write(deadline, websocket.MessageText, payload); err != nil {
			return err
		}
		subscriptions[topic] = payload
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return
		case command, ok := <-commands:
			if !ok {
				return
			}
			if command.Unsubscribe != "" {
				delete(subscriptions, command.Unsubscribe)
			} else if _, exists := subscriptions[command.Subscribe]; !exists {
				subscriptions[command.Subscribe] = nil
				if err := send(command.Subscribe); err != nil {
					return
				}
			}
		case <-tick.C:
			for _, topic := range socketTopics {
				if _, enabled := subscriptions[topic]; enabled {
					if err := send(topic); err != nil {
						return
					}
				}
			}
		case <-keepAlive.C:
			deadline, stop := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(deadline)
			stop()
			if err != nil {
				return
			}
		}
	}
}

func readSocketCommands(ctx context.Context, conn *websocket.Conn, commands chan<- socketCommand) {
	defer close(commands)
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var command socketCommand
		if kind != websocket.MessageText || json.Unmarshal(data, &command) != nil {
			continue
		}
		for _, topic := range socketTopics {
			if command.Subscribe == topic && command.Unsubscribe == "" ||
				command.Unsubscribe == topic && command.Subscribe == "" {
				select {
				case commands <- command:
				case <-ctx.Done():
					return
				}
				break
			}
		}
	}
}

func (s *Server) socketSnapshot(ctx context.Context, topic string) (any, error) {
	switch topic {
	case "tasks":
		return s.db.SourceScanStatus(ctx, s.cfg.FavoriteScanInterval, s.cfg.ScanIntervalOverride)
	case "sysInfo":
		return s.systemInfo.snapshot(ctx, s.cfg.MediaDir, s.cfg.DataDir), nil
	default:
		return s.db.ActivePageDownloads(ctx)
	}
}
