package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	bolt "go.etcd.io/bbolt"
)

//go:embed templates/* web/* docs/* PROTOCOL.md skills/blocktsa/SKILL.md
var site embed.FS

func writeJSON(w http.ResponseWriter, n int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(n)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, n int, why string) {
	writeJSON(w, n, map[string]string{"error": why})
}
func clientID(r *http.Request, trusted, cloudflare []netip.Prefix, bits int) (string, error) {
	peer, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		return "", e
	}
	ip, e := netip.ParseAddr(peer)
	if e != nil {
		return "", e
	}
	ip = ip.Unmap()
	trusts := func(a netip.Addr) bool {
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	if trusts(ip) {
		parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(parts) - 1; i >= 0 && trusts(ip); i-- {
			if len(parts) == 1 && parts[0] == "" {
				break
			}
			prev, e := netip.ParseAddr(strings.TrimSpace(parts[i]))
			if e != nil {
				return "", e
			}
			ip = prev.Unmap()
		}
	}
	for _, network := range cloudflare {
		if network.Contains(ip) {
			values := r.Header.Values("CF-Connecting-IP")
			if len(values) != 1 {
				return "", errors.New("missing edge identity")
			}
			original, e := netip.ParseAddr(values[0])
			if e != nil {
				return "", e
			}
			ip = original.Unmap()
			break
		}
	}
	if ip.Is6() {
		return netip.PrefixFrom(ip, bits).Masked().String(), nil
	}
	return ip.String(), nil
}
func retryAfter(w http.ResponseWriter) {
	now := time.Now()
	seconds := (nextBatch(now).Sub(now) + time.Second - 1) / time.Second
	w.Header().Set("Retry-After", strconv.Itoa(int(seconds)))
}
func apiPath(path string) bool {
	switch path {
	case "/statistics", "/explorer", "/stats", "/stats/events", "/manifests", "/manifests/events", "/healthz", "/readyz", "/openapi.json", "/docs/openapi.json":
		return true
	}
	return strings.HasPrefix(path, "/submit/") || strings.HasSuffix(path, "/manifest") || strings.HasSuffix(path, "/status")
}
func handler(s *Store) http.Handler {
	proxies, _ := prefixes(s.c.Proxy)
	cloudflare, _ := prefixes(s.c.Cloudflare)
	static, _ := fs.Sub(site, "web")
	assets := http.FileServer(http.FS(static))
	active := make(chan struct{}, 128)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self' https: http://localhost:* http://127.0.0.1:*; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cache-Control", "no-store")
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			problem(w, 503, "server busy")
			return
		}
		path := r.URL.Path
		var ip string
		if apiPath(path) {
			var err error
			ip, err = clientID(r, proxies, cloudflare, s.c.IPv6Bits)
			if err != nil {
				problem(w, 400, "invalid client address")
				return
			}
			if err = s.request(ip, time.Time{}); err != nil {
				retryAfter(w)
				if errors.Is(err, errRequests) {
					problem(w, 429, err.Error())
				} else {
					problem(w, 503, "request capacity unavailable")
				}
				return
			}
		}
		if len(r.URL.RequestURI()) > 1024 || r.URL.RawPath != "" || strings.Contains(path, "..") || strings.ContainsAny(path, "\\\x00") {
			problem(w, 400, "invalid path")
			return
		}
		if strings.HasPrefix(path, "/submit/") {
			if r.Method != "POST" {
				w.Header().Set("Allow", "POST")
				problem(w, 405, "POST required")
				return
			}
			if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
				problem(w, 413, "submit the hash in the URL with an empty body")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, e := url.Parse(origin)
				if e != nil || u.Host != r.Host || (u.Scheme != "https" && u.Scheme != "http") {
					problem(w, 403, "cross-origin submission")
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				problem(w, 403, "cross-site submission")
				return
			}
			h, e := parseHash(strings.TrimPrefix(path, "/submit/"))
			if e != nil {
				problem(w, 400, e.Error())
				return
			}
			st, fresh, e := s.Submit(h, ip, time.Time{})
			switch {
			case errors.Is(e, errLimit):
				retryAfter(w)
				problem(w, 429, e.Error())
			case errors.Is(e, errFull):
				w.Header().Set("Retry-After", "60")
				problem(w, 503, e.Error())
			case e != nil:
				problem(w, 503, "database unavailable")
			case fresh || st.State == "pending":
				writeJSON(w, 202, st)
			default:
				writeJSON(w, 200, st)
			}
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			w.Header().Set("Allow", "GET, HEAD")
			problem(w, 405, "GET required")
			return
		}
		switch path {
		case "/healthz":
			writeJSON(w, 200, map[string]bool{"alive": true})
			return
		case "/readyz":
			e := s.db.View(func(t *bolt.Tx) error {
				if t.Size() >= s.c.MaxDB || counter(t, "pending") >= uint64(s.c.Queue) {
					return errFull
				}
				return nil
			})
			if e != nil {
				problem(w, 503, "intake unavailable")
			} else {
				writeJSON(w, 200, map[string]bool{"ready": true})
			}
			return
		case "/stats/events":
			s.events(w, r, ip, liveView{html: r.URL.Query().Get("format") == "html"})
			return
		case "/stats":
			v, e := s.Stats(time.Now())
			if e != nil {
				problem(w, 503, "database unavailable")
			} else {
				writeJSON(w, 200, v)
			}
			return
		case "/explorer", "/manifests", "/manifests/events":
			limit := 25
			before := uint64(0)
			var e error
			if q := r.URL.Query().Get("limit"); q != "" {
				limit, e = strconv.Atoi(q)
			}
			if e != nil || limit < 1 || limit > 100 {
				problem(w, 400, "limit must be 1 through 100")
				return
			}
			if q := r.URL.Query().Get("before"); q != "" {
				before, e = strconv.ParseUint(q, 10, 64)
			}
			if e != nil {
				problem(w, 400, "invalid cursor")
				return
			}
			if path == "/explorer" {
				s.serveView(w, liveView{before: before, limit: explorerPageSize})
				return
			}
			if path == "/manifests/events" {
				s.events(w, r, ip, liveView{before: before, limit: limit, html: r.URL.Query().Get("format") == "html"})
				return
			}
			ms, e := s.Page(before, limit)
			if e != nil {
				problem(w, 503, "database unavailable")
				return
			}
			writeJSON(w, 200, ms)
			return
		case "/statistics":
			s.serveView(w, liveView{})
			return
		case "/sponsor":
			sendPage(w, sponsorPage)
			return
		case "/", "/index.html", "/verify":
			sendPage(w, appPage)
			return
		case "/openapi.json", "/docs/openapi.json":
			serveEmbedded(w, "docs/openapi.json", "application/json")
			return
		case "/SKILL.md", "/skills/blocktsa/SKILL.md":
			w.Header().Set("Content-Disposition", "inline; filename=SKILL.md")
			serveEmbedded(w, "skills/blocktsa/SKILL.md", "text/markdown; charset=utf-8")
			return
		case "/PROTOCOL.md":
			serveEmbedded(w, "PROTOCOL.md", "text/markdown; charset=utf-8")
			return
		}
		if page, ok := docPages[path]; ok {
			sendPage(w, page)
			return
		}
		if strings.HasPrefix(path, "/contract/") {
			if f, e := contractFiles.ReadFile(path[1:]); e == nil {
				w.Header().Set("Content-Type", "text/plain")
				w.Write(f)
				return
			}
		}
		if !strings.Contains(path[1:], "/") && path != "/" {
			if f, e := fs.Stat(static, path[1:]); e == nil && !f.IsDir() {
				w.Header().Set("Cache-Control", "public, max-age=300")
				assets.ServeHTTP(w, r)
				return
			}
		}
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		if len(parts) != 2 || (parts[1] != "status" && parts[1] != "manifest") {
			problem(w, 404, "unknown endpoint")
			return
		}
		h, e := parseHash(parts[0])
		if e != nil {
			problem(w, 400, e.Error())
			return
		}
		kind := r.URL.Query().Get("kind")
		if kind != "" && kind != "document" && kind != "manifest" {
			problem(w, 400, "invalid hash kind")
			return
		}
		if parts[1] == "status" {
			st, e := s.Status(h, kind)
			if errors.Is(e, errMissing) {
				problem(w, 404, "unknown hash")
			} else if e != nil {
				problem(w, 503, "database unavailable")
			} else {
				writeJSON(w, 200, st)
			}
			return
		}
		specific := r.URL.Query().Get("digest")
		if specific != "" {
			d, e := parseHash(specific)
			if e != nil || len(d) != 64 {
				problem(w, 400, "expected manifest SHA-512 digest")
				return
			}
			specific = external(d)
		}
		data, m, e := s.ReadManifest(h, kind, specific)
		if errors.Is(e, errMissing) {
			problem(w, 404, "no matching manifest available")
			return
		}
		if e != nil {
			problem(w, 503, "database unavailable")
			return
		}
		etag := strconv.Quote(m.Digest)
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "public, no-cache")
		if external(h) == m.Digest || specific != "" {
			w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		}
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "manifest.txt"}))
		w.Header().Set("Content-Type", "text/plain; charset=us-ascii")
		w.Write(data)
	})
}
func serveEmbedded(w http.ResponseWriter, path, mimeType string) {
	b, e := site.ReadFile(path)
	if e != nil {
		problem(w, 404, "file unavailable")
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Write(b)
}
func serve(ctx context.Context, c Config) error {
	s, e := openStore(c)
	if e != nil {
		return e
	}
	defer s.db.Close()
	if e = s.pin("chain", strconv.FormatInt(c.ChainID, 10)); e != nil {
		return e
	}
	var ch *Chain
	if c.AnchorMode == "active" {
		addr, e := contractAddr(c)
		if e != nil {
			return e
		}
		k, e := wallet(c)
		if e != nil {
			return e
		}
		ch = &Chain{cfg: c, key: k, address: crypto.PubkeyToAddress(k.PublicKey)}
		if e = s.pin("identity", fmt.Sprintf("%d/%s/%s", c.ChainID, addr, ch.address)); e != nil {
			return e
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	server := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Addr: c.Listen, Handler: handler(s), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	wg.Add(3)
	go func() { defer wg.Done(); s.streamUpdates(ctx) }()
	if c.DeploymentTx != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reader := Chain{cfg: c}
			reader.trackDeployment(ctx, s)
		}()
	}
	go func() {
		defer wg.Done()
		if err := s.Batch(time.Now()); err != nil {
			fmt.Println("batch recovery failed")
		}
		for {
			boundary := nextBatch(time.Now())
			timer := time.NewTimer(time.Until(boundary))
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				if e := s.Batch(time.Now().UTC()); e != nil {
					fmt.Println("batch persistence failed")
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				if ch != nil {
					_ = ch.work(ctx, s, now)
				}
				if e := s.Prune(now); e != nil {
					fmt.Println("expiry maintenance failed")
				}
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case <-ctx.Done():
		stop, end := context.WithTimeout(context.Background(), 15*time.Second)
		defer end()
		return server.Shutdown(stop)
	case e := <-done:
		return e
	}
}
