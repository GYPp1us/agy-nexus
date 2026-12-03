package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/GYPp1us/agy-nexus/relay/internal/auth"
	"github.com/GYPp1us/agy-nexus/relay/internal/tunnel"
)

const Version = "0.1.0"

type Server struct {
	guard     *auth.Guard
	hub       *tunnel.Hub
	transport *http.Transport
}

func New(guard *auth.Guard, hub *tunnel.Hub) *Server {
	return &Server{
		guard: guard,
		hub:   hub,
		transport: &http.Transport{
			DialContext:           hub.DialContext,
			ForceAttemptHTTP2:     false,
			MaxIdleConns:          64,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 0,
		},
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Reverse tunnel endpoint for PC daemon
	if r.URL.Path == "/_nexus/tunnel" {
		if !s.guard.CheckTunnel(r) {
			http.NotFound(w, r)
			return
		}
		s.hub.HandleTunnelWS(w, r)
		return
	}

	// 2. Client authentication cookie bootstrap
	if r.URL.Path == "/_nexus/auth" {
		tok := r.URL.Query().Get("token")
		if tok == "" {
			tok = r.Header.Get("X-Nexus-Token")
		}
		if !s.guard.CheckClientTokenValue(tok) {
			http.NotFound(w, r)
			return
		}
		s.guard.SetSessionCookie(w, r)
		if strings.Contains(r.Header.Get("Accept"), "application/json") || r.URL.Query().Get("json") == "1" {
			online, since := s.hub.Status()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          true,
				"version":     Version,
				"daemonOnline": online,
				"connectedAt": since,
			})
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	// 3. Enforce client auth on all other paths 鈥?stealth 404 for unauthenticated traffic
	if !s.guard.CheckClient(r) {
		http.NotFound(w, r)
		return
	}

	// Relay-level status endpoint (works even if PC daemon is offline)
	if r.URL.Path == "/_nexus/relay-status" {
		online, since := s.hub.Status()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":           true,
			"version":      Version,
			"daemonOnline": online,
			"connectedAt":  since,
		})
		return
	}

	// 4. WebSocket passthrough over yamux stream
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.proxyWebSocket(w, r)
		return
	}

	// 5. Standard HTTP/Connect-RPC reverse proxy over yamux stream
	target := &url.URL{Scheme: "http", Host: "daemon.local"}
	rp := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.Host = target.Host
		},
		Transport:     s.transport,
		FlushInterval: -1,
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			if strings.HasPrefix(req.URL.Path, "/_nexus/api/") || strings.Contains(req.Header.Get("Accept"), "application/json") {
				rw.Header().Set("Content-Type", "application/json")
				rw.WriteHeader(http.StatusServiceUnavailable)
				_, _ = fmt.Fprintf(rw, `{"ok":false,"daemonOnline":false,"error":%q}`, err.Error())
				return
			}
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			rw.WriteHeader(http.StatusServiceUnavailable)
			_, _ = rw.Write([]byte(daemonOfflineHTML))
		},
	}
	rp.ServeHTTP(w, r)
}

func (s *Server) proxyWebSocket(w http.ResponseWriter, r *http.Request) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	upConn, err := s.hub.DialContext(r.Context(), "tcp", "daemon.local")
	if err != nil {
		http.Error(w, "daemon offline", http.StatusServiceUnavailable)
		return
	}
	defer upConn.Close()

	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer clientConn.Close()

	outReq := r.Clone(r.Context())
	outReq.Host = "daemon.local"
	outReq.Header.Set("Host", "daemon.local")
	if err := outReq.Write(upConn); err != nil {
		return
	}

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upConn, clientBuf)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(clientConn, upConn)
		done <- struct{}{}
	}()
	<-done
}

const daemonOfflineHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>AGY Nexus - PC 鏈笂绾?/title>
<style>
  body { font-family: system-ui, sans-serif; background: #0f1115; color: #e6eaf2; display:flex; align-items:center; justify-content:center; height:100vh; margin:0; }
  .card { background:#181c24; border:1px solid #2a3140; border-radius:16px; padding:28px 32px; max-width:420px; text-align:center; }
  h2 { margin:0 0 10px; font-size:20px; }
  p { color:#9aa6bd; font-size:14px; line-height:1.6; }
  button { margin-top:14px; background:#3b82f6; color:#fff; border:none; border-radius:10px; padding:10px 18px; font-size:14px; cursor:pointer; }
</style>
</head>
<body>
<div class="card">
  <h2>PC 瀹堟姢杩涚▼鏆傛湭鍦ㄧ嚎</h2>
  <p>HZ 杞彂鑺傜偣宸插氨缁紝姝ｅ湪绛夊緟鏈湴鐢佃剳涓婄殑 agy-nexus-daemon 寤虹珛闅ч亾杩炴帴锛岄〉闈㈡瘡 4 绉掕嚜鍔ㄥ埛鏂般€?/p>
  <button onclick="location.reload()">绔嬪嵆閲嶈瘯</button>
</div>
<script>setTimeout(()=>location.reload(), 4000);</script>
</body>
</html>`
