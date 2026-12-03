package proxy

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/GYPp1us/agy-nexus/daemon/internal/agy"
)

type Handler struct {
	agyMgr    *agy.Manager
	transport *http.Transport
}

func NewHandler(agyMgr *agy.Manager) *Handler {
	return &Handler{
		agyMgr: agyMgr,
		transport: &http.Transport{
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     false,
			MaxIdleConns:          64,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 0, // Allow long-lived Connect-RPC streams
		},
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	info := h.agyMgr.GetLSInfo()
	if info.HTTPSPort <= 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(offlinePageHTML))
		return
	}

	targetHost := fmt.Sprintf("127.0.0.1:%d", info.HTTPSPort)

	// Handle WebSocket upgrade transparently
	if isWebSocketUpgrade(r) {
		h.proxyWebSocket(w, r, targetHost, info.CSRFToken)
		return
	}

	targetURL := &url.URL{
		Scheme: "https",
		Host:   targetHost,
	}

	rp := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = targetURL.Scheme
			req.URL.Host = targetURL.Host
			req.Host = targetHost
			req.Header.Set("Origin", "https://"+targetHost)
			if ref := req.Header.Get("Referer"); ref != "" {
				if u, err := url.Parse(ref); err == nil {
					u.Scheme = "https"
					u.Host = targetHost
					req.Header.Set("Referer", u.String())
				}
			}
			if info.CSRFToken != "" {
				if req.Header.Get("x-codeium-csrf-token") == "" {
					req.Header.Set("x-codeium-csrf-token", info.CSRFToken)
				}
				if req.Header.Get("x-antigravity-csrf-token") == "" {
					req.Header.Set("x-antigravity-csrf-token", info.CSRFToken)
				}
			}
		},
		Transport:     h.transport,
		FlushInterval: -1, // Streaming responses flush immediately
		ModifyResponse: func(resp *http.Response) error {
			// Relax frame-ancestors so embedded views / Android WebView work smoothly
			resp.Header.Del("Content-Security-Policy")
			resp.Header.Del("Cross-Origin-Opener-Policy")

			// Optimize static bundle caching for 3Mbps HZ bandwidth
			if isCacheableStaticAsset(r.URL.Path) && resp.StatusCode == http.StatusOK {
				resp.Header.Set("Cache-Control", "public, max-age=86400, stale-while-revalidate=604800")
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(rw, `{"error":"upstream language_server unreachable","detail":%q}`, err.Error())
		},
	}

	rp.ServeHTTP(w, r)
}

func isCacheableStaticAsset(p string) bool {
	if p == "/main.js" || p == "/prism_bundle.js" || p == "/jetbox.css" || p == "/compiled_tailwind.css" {
		return true
	}
	for _, ext := range []string{".js", ".css", ".woff2", ".woff", ".ttf", ".svg", ".png", ".webp", ".wasm"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func (h *Handler) proxyWebSocket(w http.ResponseWriter, r *http.Request, targetHost, csrfToken string) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "websocket hijack unsupported", http.StatusInternalServerError)
		return
	}
	upConn, err := tls.Dial("tcp", targetHost, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		http.Error(w, "upstream websocket dial failed", http.StatusBadGateway)
		return
	}
	defer upConn.Close()

	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer clientConn.Close()

	outReq := r.Clone(r.Context())
	outReq.Host = targetHost
	outReq.Header.Set("Host", targetHost)
	outReq.Header.Set("Origin", "https://"+targetHost)
	if csrfToken != "" {
		if outReq.Header.Get("x-codeium-csrf-token") == "" {
			outReq.Header.Set("x-codeium-csrf-token", csrfToken)
		}
		if outReq.Header.Get("x-antigravity-csrf-token") == "" {
			outReq.Header.Set("x-antigravity-csrf-token", csrfToken)
		}
	}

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

const offlinePageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>AGY Nexus - 绛夊緟鍚庣灏辩华</title>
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
  <h2>Antigravity 鍚庣鍚姩涓?/ 鏈繛鎺?/h2>
  <p>PC 绔畧鎶よ繘绋嬪湪绾匡紝浣嗗皻鏈帰娴嬪埌娲昏穬鐨?Antigravity language_server銆傛鍦ㄨ嚜鍔ㄩ噸杩烇紝涔熷彲浠ョ偣鍑讳笅鏂归噸鍚€?/p>
  <button onclick="fetch('/_nexus/api/agy/restart',{method:'POST'}).then(()=>setTimeout(()=>location.reload(),3000))">閫氳繃浠ｇ悊閲嶅惎 AGY</button>
</div>
<script>setTimeout(()=>location.reload(), 4000);</script>
</body>
</html>`
