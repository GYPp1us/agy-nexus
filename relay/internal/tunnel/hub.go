package tunnel

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

var ErrDaemonOffline = errors.New("pc daemon is not connected")

type Hub struct {
	upgrader websocket.Upgrader

	mu          sync.RWMutex
	session     *yamux.Session
	connectedAt time.Time
	remoteAddr  string
}

func NewHub() *Hub {
	return &Hub{
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 * 1024,
			WriteBufferSize: 32 * 1024,
			CheckOrigin:     func(_ *http.Request) bool { return true },
		},
	}
}

func (h *Hub) HandleTunnelWS(w http.ResponseWriter, r *http.Request) {
	ws, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[relay] websocket upgrade error: %v", err)
		return
	}

	ymCfg := yamux.DefaultConfig()
	ymCfg.EnableKeepAlive = true
	ymCfg.KeepAliveInterval = 15 * time.Second
	ymCfg.ConnectionWriteTimeout = 20 * time.Second
	ymCfg.LogOutput = io.Discard

	session, err := yamux.Client(newWSConn(ws), ymCfg)
	if err != nil {
		log.Printf("[relay] yamux client init error: %v", err)
		_ = ws.Close()
		return
	}

	h.mu.Lock()
	old := h.session
	h.session = session
	h.connectedAt = time.Now().UTC()
	h.remoteAddr = r.RemoteAddr
	h.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	log.Printf("[relay] daemon tunnel established from %s", r.RemoteAddr)

	<-session.CloseChan()
	log.Printf("[relay] daemon tunnel closed (%s)", r.RemoteAddr)

	h.mu.Lock()
	if h.session == session {
		h.session = nil
	}
	h.mu.Unlock()
}

func (h *Hub) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	h.mu.RLock()
	s := h.session
	h.mu.RUnlock()
	if s == nil || s.IsClosed() {
		return nil, ErrDaemonOffline
	}
	return s.Open()
}

func (h *Hub) Status() (online bool, connectedAt string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.session != nil && !h.session.IsClosed() {
		return true, h.connectedAt.Format(time.RFC3339)
	}
	return false, ""
}

// wsConn adapts a *websocket.Conn into a net.Conn for yamux.
type wsConn struct {
	ws   *websocket.Conn
	rMu  sync.Mutex
	wMu  sync.Mutex
	curr io.Reader
}

func newWSConn(ws *websocket.Conn) *wsConn {
	return &wsConn{ws: ws}
}

func (w *wsConn) Read(p []byte) (int, error) {
	w.rMu.Lock()
	defer w.rMu.Unlock()
	for {
		if w.curr == nil {
			mt, r, err := w.ws.NextReader()
			if err != nil {
				return 0, err
			}
			if mt != websocket.BinaryMessage && mt != websocket.TextMessage {
				continue
			}
			w.curr = r
		}
		n, err := w.curr.Read(p)
		if err == io.EOF {
			w.curr = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (w *wsConn) Write(p []byte) (int, error) {
	w.wMu.Lock()
	defer w.wMu.Unlock()
	if err := w.ws.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *wsConn) Close() error                       { return w.ws.Close() }
func (w *wsConn) LocalAddr() net.Addr                { return w.ws.LocalAddr() }
func (w *wsConn) RemoteAddr() net.Addr               { return w.ws.RemoteAddr() }
func (w *wsConn) SetDeadline(t time.Time) error      { _ = w.ws.SetReadDeadline(t); return w.ws.SetWriteDeadline(t) }
func (w *wsConn) SetReadDeadline(t time.Time) error  { return w.ws.SetReadDeadline(t) }
func (w *wsConn) SetWriteDeadline(t time.Time) error { return w.ws.SetWriteDeadline(t) }
