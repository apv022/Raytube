package raytube

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Which addresses this node fetches from. An address the operator typed may be anywhere, a home
// network included. An address learned from someone else's catalog, index or web page may only be
// on the public internet (or an onion), so a stranger can't make this node call things inside the
// operator's network. A learned private address is accepted only when an address the operator
// typed for the same channel or node is private too: then the whole group lives on that network.

var errPrivate = errors.New("that address is on a private network; type it in yourself to use it")

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func privateIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() || cgnat.Contains(ip) ||
		netip.MustParsePrefix("0.0.0.0/8").Contains(ip) || netip.MustParsePrefix("240.0.0.0/4").Contains(ip)
}

// privateHost reports whether u names a private address without looking anything up.
func privateHost(u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return true
	}
	h := strings.ToLower(p.Hostname())
	if ip, err := netip.ParseAddr(h); err == nil {
		return privateIP(ip)
	}
	for _, s := range []string{"localhost", "local", "lan", "home", "internal", "sol", "home.arpa"} {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return !strings.Contains(h, ".")
}

func isOnion(u string) bool {
	p, err := url.Parse(u)
	return err == nil && strings.HasSuffix(strings.ToLower(p.Hostname()), ".onion")
}

// guardedDial refuses private addresses after name resolution, so a public name that points
// inside is refused as well.
func guardedDial(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 20 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || privateIP(ap.Addr()) {
			return errPrivate
		}
		return nil
	}}
	return d.DialContext(ctx, network, addr)
}

// normalizeSocks accepts host:port, socks5://host:port and socks5h://host:port.
func normalizeSocks(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if _, rest, ok := strings.Cut(s, "://"); ok {
		if !strings.HasPrefix(s, "socks5://") && !strings.HasPrefix(s, "socks5h://") {
			return nil, fmt.Errorf("%q is not a SOCKS5 address", s)
		}
		s = rest
	}
	host, port, err := net.SplitHostPort(strings.TrimRight(s, "/"))
	if err != nil || host == "" || port == "" {
		return nil, fmt.Errorf("a Tor SOCKS address looks like 127.0.0.1:9050")
	}
	return &url.URL{Scheme: "socks5h", Host: net.JoinHostPort(host, port)}, nil
}

// torSocks is the proxy for .onion nodes: the configured one, or a Tor already listening on this
// machine (the system service on 9050, Tor Browser on 9150).
func (a *App) torSocks() *url.URL {
	if u, _ := normalizeSocks(a.cfg.Socks); u != nil {
		return u
	}
	a.mu.Lock()
	set := a.st.Settings.TorSocks
	a.mu.Unlock()
	if u, _ := normalizeSocks(set); u != nil {
		return u
	}
	for _, p := range []string{"9050", "9150"} {
		if c, err := net.DialTimeout("tcp", "127.0.0.1:"+p, 300*time.Millisecond); err == nil {
			c.Close()
			return &url.URL{Scheme: "socks5h", Host: "127.0.0.1:" + p}
		}
	}
	return nil
}

func noRedirect(*http.Request, []*http.Request) error {
	return errors.New("redirects are not followed")
}

// makeClients builds the two fetch clients: open (any address) and guarded (public ones only).
// Both send .onion names to Tor, and everything when --socks was given.
func (a *App) makeClients() {
	mk := func(dial func(context.Context, string, string) (net.Conn, error)) *http.Client {
		return &http.Client{CheckRedirect: noRedirect, Transport: &http.Transport{
			ResponseHeaderTimeout: 60 * time.Second, MaxIdleConnsPerHost: 4, IdleConnTimeout: time.Minute, DialContext: dial,
			Proxy: func(r *http.Request) (*url.URL, error) {
				if isOnion(r.URL.String()) {
					if u := a.torSocks(); u != nil {
						return u, nil
					}
					return nil, errors.New("this is an .onion address, and no Tor was found on this machine; install Tor or set its SOCKS address in Node settings")
				}
				return normalizeSocks(a.cfg.Socks)
			}}}
	}
	// A proxy is dialed by its own address, which is local on purpose.
	guarded := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if u := a.torSocks(); u != nil && addr == u.Host {
			return (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, network, addr)
		}
		return guardedDial(ctx, network, addr)
	}
	a.client = mk((&net.Dialer{Timeout: 20 * time.Second}).DialContext)
	a.guarded = mk(guarded)
}

// clientFor picks the client for fetching u, given the addresses the operator typed for it.
func (a *App) clientFor(u string, typed []string) (*http.Client, error) {
	if a.cfg.HTTPClient != nil {
		return a.cfg.HTTPClient, nil
	}
	base := baseOf(u)
	for _, t := range typed {
		if baseOf(t) == base || privateHost(t) {
			return a.client, nil
		}
	}
	if privateHost(u) {
		return nil, errPrivate
	}
	return a.guarded, nil
}

// baseOf is u's scheme and host.
func baseOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(p.Scheme + "://" + p.Host)
}
