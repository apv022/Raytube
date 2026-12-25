package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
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
		if !editorCaller(r, allowed) || r.Method != http.MethodGet || r.URL.Path != studioStream {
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

func editorCaller(r *http.Request, allowed string) bool {
	c := sol.CallerOf(r)
	return allowed != "" && c.Self && !c.IsAgent() && c.Device != "" && c.Person != "" && (c.Device == allowed || allowed == ownDevices)
}

// ownDevices as the allowed device is any of the owner's: RayTube's own list then decides.
const ownDevices = "*"

// Sol lets an app dial only itself on the owner's other devices. The launcher is its own Sol app
// (raytube-studio), so the host runs one too: its gate takes the launcher's stream, checks
// that it is one of the owner's devices and passes the requests to RayTube over a private socket in
// the library's folder. RayTube then checks the device against its list (This node, Devices), as it
// does for every Studio request. The socket exists only after an install with --allow.
func studioSocket(data string) string { return filepath.Join(data, "run", "studio.sock") }

// viaDir calls f with a path to sock that fits in a socket address, however deep the folder is.
func viaDir(sock string, f func(string) error) error {
	if len(sock) < 100 {
		return f(sock)
	}
	d, err := os.Open(filepath.Dir(sock))
	if err != nil {
		return err
	}
	defer d.Close()
	return f(fmt.Sprintf("/proc/self/fd/%d/%s", d.Fd(), filepath.Base(sock)))
}

// serveGateSocket serves the Studio to the gate until ctx ends. The caller holds the library's
// lock, so a socket left behind belongs to nobody.
func serveGateSocket(ctx context.Context, data string, open bool, studio http.Handler) error {
	sock := studioSocket(data)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Dir(sock), 0700); err != nil {
		return err
	}
	_ = os.Remove(sock)
	if !open {
		return nil
	}
	var l net.Listener
	err := viaDir(sock, func(p string) error {
		u, err := net.ListenUnix("unix", &net.UnixAddr{Name: p, Net: "unix"})
		if err == nil {
			u.SetUnlinkOnClose(false)
			l = u
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0600); err != nil {
		l.Close()
		return err
	}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !editorCaller(r, ownDevices) {
			http.Error(w, "Studio pairing required", http.StatusForbidden)
			return
		}
		studio.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(l) }()
	go func() { <-ctx.Done(); srv.Close(); _ = os.Remove(sock) }()
	return nil
}

// studioGate is the host's half of raytube-studio.
func studioGate(data string, other http.Handler) http.Handler {
	gate := pairedHost(gateProxy(data), ownDevices)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sol.IsStream(r) {
			gate.ServeHTTP(w, r)
			return
		}
		other.ServeHTTP(w, r)
	})
}

func gateProxy(data string) http.Handler {
	return &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", "studio"
		},
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (conn net.Conn, err error) {
			err = viaDir(studioSocket(data), func(p string) error {
				conn, err = (&net.Dialer{}).DialContext(ctx, "unix", p)
				return err
			})
			return conn, err
		}},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "RayTube isn't running on this host.", http.StatusServiceUnavailable)
		},
	}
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

// The launcher can reach exactly one app, its own other half, on one device of this person.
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
			return api.Dial(ctx, sol.DialRequest{Person: person, Device: host, App: launcherID, Path: studioStream})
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
