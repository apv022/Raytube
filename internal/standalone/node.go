// Package standalone runs RayTube nodes outside Sol: a node with a token-protected studio (for
// `raytube serve`), and the two-node demo that `raytube demo` and the browser tests share.
package standalone

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/raytube"
)

// node is one standalone RayTube node: the app, its token-protected studio and (optionally) its
// public listener.
type Node struct {
	App       *raytube.App
	Token     string
	Studio    string // http://host:port of the studio
	Public    string // http://host:port of the public listener, "" if off
	studioSrv *http.Server
}

func StudioToken(data string) (string, error) {
	p := filepath.Join(data, "studio.token")
	if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := hex.EncodeToString(b)
	return t, os.WriteFile(p, []byte(t+"\n"), 0o600)
}

// startNode opens a node. studioAddr and publicAddr must be loopback addresses.
func StartNode(ctx context.Context, cfg raytube.Config, studioAddr, publicAddr string) (*Node, error) {
	if err := os.MkdirAll(cfg.Data, 0o700); err != nil {
		return nil, err
	}
	app, err := raytube.New(cfg)
	if err != nil {
		return nil, err
	}
	if err := app.Start(ctx); err != nil {
		return nil, err
	}
	n := &Node{App: app}
	if n.Token, err = StudioToken(cfg.Data); err != nil {
		app.Stop()
		return nil, err
	}
	if err := loopbackOnly(studioAddr); err != nil {
		app.Stop()
		return nil, err
	}
	ln, err := net.Listen("tcp", studioAddr)
	if err != nil {
		app.Stop()
		return nil, err
	}
	n.Studio = "http://" + ln.Addr().String()
	n.studioSrv = &http.Server{Handler: Gate(n.Token, app.StudioHandler()), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = n.studioSrv.Serve(ln) }()
	if publicAddr != "" {
		addr, err := app.ServePublic(publicAddr)
		if err != nil {
			n.Stop()
			return nil, err
		}
		n.Public = "http://" + addr
	}
	return n, nil
}

func (n *Node) Stop() {
	if n.studioSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = n.studioSrv.Shutdown(ctx)
		cancel()
	}
	n.App.Stop()
}

func loopbackOnly(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("%s: the studio binds loopback only", addr)
	}
	return nil
}

const cookieName = "raytube_studio"

// studioGate stands in for the Sol daemon on a standalone node: it admits only requests that
// carry the studio token (bearer header, cookie, or once as ?token= which becomes a cookie),
// refuses cross-origin writes, and marks admitted requests as the owner's own (Sol-Self).
// Caller headers a client sends are always dropped.
func Gate(token string, h http.Handler) http.Handler {
	ok := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(token)) == 1 }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k := range r.Header {
			if strings.HasPrefix(strings.ToLower(k), "sol-") {
				r.Header.Del(k)
			}
		}
		if t := r.URL.Query().Get("token"); t != "" && r.Method == http.MethodGet && ok(t) {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			q := r.URL.Query()
			q.Del("token")
			u := *r.URL
			u.RawQuery = q.Encode()
			http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
			return
		}
		authed := false
		if b, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found && ok(b) {
			authed = true
		} else if c, err := r.Cookie(cookieName); err == nil && ok(c.Value) {
			authed = true
			if o := r.Header.Get("Origin"); r.Method != http.MethodGet && r.Method != http.MethodHead && o != "" && o != "http://"+r.Host {
				authed = false
			}
		}
		if !authed {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			http.Error(w, "RayTube studio: sign in through Sol or authenticate with the private studio.token from the data directory.", http.StatusUnauthorized)
			return
		}
		r.Header.Set("Sol-Self", "1")
		r.Header.Set("Sol-Person", "owner")
		r.Header.Set("Sol-Device", "local")
		h.ServeHTTP(w, r)
	})
}

func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}
