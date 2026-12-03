package tunnel

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/GemiNeko/agy-nexus/daemon/internal/config"
)

type Client struct {
	cfgStore  *config.Store
	handler   http.Handler
	connected atomic.Bool
	lastErr   atomic.Value
	connectedAt atomic.Value
}

func NewClient(cfgStore *config.Store, handler http.Handler) *Client {
	return &Client{
		cfgStore: cfgStore,
		handler:  handler,
	}
}

func (c *Client) Status() (bool, string, string) {
	errStr, _ := c.lastErr.Load().(string)
	since, _ := c.connectedAt.Load().(string)
	return c.connected.Load(), errStr, since
}

func (c *Client) Run(ctx context.Context) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		cfg := c.cfgStore.Get()
		if cfg.RelayURL == "" || cfg.TunnelSecret == "" {
			c.connected.Store(false)
			c.lastErr.Store("relayUrl or tunnelSecret not configured")
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				continue
			}
		}

		err := c.connectOnce(ctx, cfg.RelayURL, cfg.TunnelSecret)
		c.connected.Store(false)
		if err != nil {
			c.lastErr.Store(err.Error())
			log.Printf("[tunnel] disconnected: %v (retrying in %s)", err, backoff)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 15*time.Second {
			backoff *= 2
		}
	}
}

func (c *Client) connectOnce(ctx context.Context, relayURL, secret string) error {
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+secret)

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	ws, resp, err := dialer.DialContext(ctx, relayURL, hdr)
	if err != nil {
		if resp != nil {
			return &dialError{code: resp.StatusCode, err: err}
		}
		return err
	}
	defer ws.Close()

	ymCfg := yamux.DefaultConfig()
	ymCfg.EnableKeepAlive = true
	ymCfg.KeepAliveInterval = 15 * time.Second
	ymCfg.ConnectionWriteTimeout = 20 * time.Second
	ymCfg.LogOutput = io.Discard

	session, err := yamux.Server(newWSConn(ws), ymCfg)
	if err != nil {
		return err
	}
	defer session.Close()

	c.connected.Store(true)
	c.lastErr.Store("")
	c.connectedAt.Store(time.Now().UTC().Format(time.RFC3339))
	log.Printf("[tunnel] connected to relay %s", relayURL)

	srv := &http.Server{
		Handler:           c.handler,
		ReadHeaderTimeout: 30 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(session)
	}()

	select {
	case <-ctx.Done():
		_ = session.Close()
		return ctx.Err()
	case err := <-errCh:
		return err
	}
}

type dialError struct {
	code int
	err  error
}

func (e *dialError) Error() string {
	return e.err.Error()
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
