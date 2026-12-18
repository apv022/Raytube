package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

const studioStream = "/studio-stream-v1"

// There is no separate TCP listener. Only the Sol session carrying this
// upgrade identifies the caller. Headers inside the stream are untrusted.
func pairedHost(studio http.Handler, allowed string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sol.IsStream(r) {
			studio.ServeHTTP(w, r)
			return
		}
		c := sol.CallerOf(r)
		if r.Method != http.MethodGet || r.URL.Path != studioStream || allowed == "" || !c.Self || c.IsAgent() || c.Device != allowed || c.Person == "" {
			http.Error(w, "Studio pairing required", http.StatusForbidden)
			return
		}
		conn, _, err := sol.AcceptStream(w, r)
		if err != nil {
			return
		}
		srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, inner *http.Request) {
			if inner.Method == http.MethodConnect || inner.URL.IsAbs() || strings.HasPrefix(inner.URL.Path, "/_sol/") || inner.Header.Get("Upgrade") != "" {
				http.NotFound(w, inner)
				return
			}
			stripPrivate(inner.Header)
			inner.Header.Set("Sol-Self", "1")
			inner.Header.Set("Sol-Device", c.Device)
			inner.Header.Set("Sol-Person", c.Person)
			studio.ServeHTTP(w, inner)
		})}
		srv.SetKeepAlivesEnabled(false)
		_ = srv.Serve(&streamListener{conn: conn})
	})
}

type streamListener struct {
	conn     net.Conn
	accepted bool
}

func (l *streamListener) Accept() (net.Conn, error) {
	if l.accepted {
		return nil, net.ErrClosed
	}
	l.accepted = true
	return l.conn, nil
}
func (l *streamListener) Close() error   { return nil }
func (l *streamListener) Addr() net.Addr { return l.conn.LocalAddr() }

func stripPrivate(h http.Header) {
	for name := range h {
		if strings.HasPrefix(strings.ToLower(name), "sol-") {
			delete(h, name)
		}
	}
	for _, name := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Referer", "Origin"} {
		h.Del(name)
	}
}

// The launcher can reach exactly one app on one device of this person.
// Every request (including an upload or event stream) gets a fresh Sol dial.
func pairedLauncher(api sol.API, person, host string) http.Handler {
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "studio"
			pr.Out.Host = "studio"
			stripPrivate(pr.Out.Header)
		},
		Transport: &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: time.Minute, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			return api.Dial(ctx, sol.DialRequest{Person: person, Device: host, App: "raytube", Path: studioStream})
		}},
		ModifyResponse: func(r *http.Response) error { r.Header.Del("Set-Cookie"); return nil },
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "Studio unavailable. Check that the host is online and allows this paired device.", http.StatusServiceUnavailable)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := sol.CallerOf(r)
		if !c.Self || c.IsAgent() || sol.IsStream(r) || host == "" || person == "" || c.Person != person {
			http.Error(w, "Private Studio", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/studio", http.StatusSeeOther)
			return
		}
		p.ServeHTTP(w, r)
	})
}
