package main

// A minimal Chrome DevTools Protocol client over a minimal WebSocket client (stdlib only), just
// enough to open pages, evaluate JavaScript, emulate a phone and take screenshots.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type wsConn struct {
	c  net.Conn
	br *bufio.Reader
	mu sync.Mutex
}

func wsDial(u string) (*wsConn, error) {
	pu, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("tcp", pu.Host, 5*time.Second)
	if err != nil {
		return nil, err
	}
	kb := make([]byte, 16)
	_, _ = rand.Read(kb)
	key := base64.StdEncoding.EncodeToString(kb)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", pu.RequestURI(), pu.Host, key)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		c.Close()
		return nil, err
	}
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(h[:]) {
		c.Close()
		return nil, errors.New("websocket handshake failed: " + resp.Status)
	}
	return &wsConn{c: c, br: br}, nil
}

func (w *wsConn) write(p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	hdr := []byte{0x81}
	n := len(p)
	switch {
	case n < 126:
		hdr = append(hdr, byte(0x80|n))
	case n < 65536:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := make([]byte, 4)
	_, _ = rand.Read(mask)
	hdr = append(hdr, mask...)
	b := make([]byte, n)
	for i := range p {
		b[i] = p[i] ^ mask[i%4]
	}
	_, err := w.c.Write(append(hdr, b...))
	return err
}

func (w *wsConn) read() ([]byte, error) {
	var msg []byte
	for {
		h := make([]byte, 2)
		if _, err := io.ReadFull(w.br, h); err != nil {
			return nil, err
		}
		fin, op := h[0]&0x80 != 0, h[0]&0x0f
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			b := make([]byte, 2)
			if _, err := io.ReadFull(w.br, b); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b))
		case 127:
			b := make([]byte, 8)
			if _, err := io.ReadFull(w.br, b); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b)
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(w.br, p); err != nil {
			return nil, err
		}
		if op == 8 {
			return nil, io.EOF
		}
		if op == 9 || op == 10 {
			continue
		}
		msg = append(msg, p...)
		if fin {
			return msg, nil
		}
	}
}

// browser is a headless Chromium driven over CDP.
type browser struct {
	cmd     *exec.Cmd
	c       *cdpConn
	session string
	dir     string
	tab     bool // a second tab: close only closes the target
	target  string
}

// cdpConn is the one DevTools connection that every tab shares.
type cdpConn struct {
	ws      *wsConn
	mu      sync.Mutex
	id      int
	pending map[int]chan cdpResp
	logs    []string
}

type cdpResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func startBrowser(bin string) (*browser, error) {
	dir, err := os.MkdirTemp("", "raytube-chrome-")
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cmd := exec.Command(bin, "--headless=new", "--no-sandbox", "--no-zygote", "--disable-gpu", "--mute-audio",
		"--autoplay-policy=no-user-gesture-required", "--no-first-run", "--hide-scrollbars",
		fmt.Sprintf("--remote-debugging-port=%d", port), "--user-data-dir="+dir, "about:blank")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b := &browser{cmd: cmd, c: &cdpConn{pending: map[int]chan cdpResp{}}, dir: dir}
	var wsURL string
	for i := 0; i < 100 && wsURL == ""; i++ {
		time.Sleep(100 * time.Millisecond)
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
		if err != nil {
			continue
		}
		var v struct {
			WS string `json:"webSocketDebuggerUrl"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&v)
		resp.Body.Close()
		wsURL = v.WS
	}
	if wsURL == "" {
		b.close()
		return nil, errors.New("chromium did not start")
	}
	if b.c.ws, err = wsDial(wsURL); err != nil {
		b.close()
		return nil, err
	}
	go b.loop()
	if err := b.attach(); err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

// newTab opens another page in the same browser (its own storage partition is shared).
func (b *browser) newTab() (*browser, error) {
	t := &browser{c: b.c, tab: true}
	if err := t.attach(); err != nil {
		return nil, err
	}
	return t, nil
}

func (b *browser) attach() error {
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := b.call("", "Target.createTarget", map[string]any{"url": "about:blank"}, &t); err != nil {
		return err
	}
	b.target = t.TargetID
	var s struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.call("", "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true}, &s); err != nil {
		return err
	}
	b.session = s.SessionID
	_ = b.call(b.session, "Page.enable", nil, nil)
	_ = b.call(b.session, "Runtime.enable", nil, nil)
	return nil
}

func (b *browser) loop() {
	for {
		raw, err := b.c.ws.read()
		if err != nil {
			return
		}
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			cdpResp
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.ID != 0 {
			b.c.mu.Lock()
			ch := b.c.pending[m.ID]
			delete(b.c.pending, m.ID)
			b.c.mu.Unlock()
			if ch != nil {
				ch <- m.cdpResp
			}
			continue
		}
		if m.Method == "Runtime.consoleAPICalled" || m.Method == "Runtime.exceptionThrown" {
			b.c.mu.Lock()
			b.c.logs = append(b.c.logs, string(m.Params))
			b.c.mu.Unlock()
		}
	}
}

func (b *browser) call(session, method string, params any, out any) error {
	b.c.mu.Lock()
	b.c.id++
	id := b.c.id
	ch := make(chan cdpResp, 1)
	b.c.pending[id] = ch
	b.c.mu.Unlock()
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	raw, _ := json.Marshal(msg)
	if err := b.c.ws.write(raw); err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-time.After(60 * time.Second):
		return fmt.Errorf("%s: timed out", method)
	}
}

func (b *browser) navigate(u string) error {
	return b.call(b.session, "Page.navigate", map[string]any{"url": u}, nil)
}

// eval runs an expression (awaiting a returned promise) and decodes its JSON value into out.
func (b *browser) eval(expr string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := b.call(b.session, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true}, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		return fmt.Errorf("js: %s %s", r.Exception.Text, r.Exception.Exception.Description)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// waitJS polls a boolean expression until it is true.
func (b *browser) waitJS(ctx context.Context, expr string, max time.Duration) error {
	deadline := time.Now().Add(max)
	for {
		var ok bool
		err := b.eval(expr, &ok)
		if err == nil && ok {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("waiting for %s: %v", expr, err)
			}
			return fmt.Errorf("timed out waiting for %s", expr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// viewport sets the page size; mobile emulates a phone (touch, mobile UA, device scale).
func (b *browser) viewport(w, h int, mobile bool) error {
	scale := 1.0
	if mobile {
		scale = 3
		_ = b.call(b.session, "Emulation.setUserAgentOverride", map[string]any{"userAgent": "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0 Mobile Safari/537.36"}, nil)
		_ = b.call(b.session, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	}
	return b.call(b.session, "Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": h, "deviceScaleFactor": scale, "mobile": mobile}, nil)
}

func (b *browser) screenshot(path string) error {
	var r struct {
		Data string `json:"data"`
	}
	if err := b.call(b.session, "Page.captureScreenshot", map[string]any{"format": "png"}, &r); err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(r.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func (b *browser) consoleLogs() string {
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	return strings.Join(b.c.logs, "\n")
}

func (b *browser) close() {
	if b.tab {
		_ = b.call("", "Target.closeTarget", map[string]any{"targetId": b.target}, nil)
		return
	}
	if b.c.ws != nil {
		b.c.ws.c.Close()
	}
	if b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
	}
	os.RemoveAll(b.dir)
}

// setFile puts a local file into the page's file input matching selector, as if picked.
func (b *browser) setFile(selector, path string) error {
	var r struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	q, _ := json.Marshal(selector)
	if err := b.call(b.session, "Runtime.evaluate", map[string]any{"expression": "document.querySelector(" + string(q) + ")"}, &r); err != nil {
		return err
	}
	if r.Result.ObjectID == "" {
		return fmt.Errorf("no element %s", selector)
	}
	if err := b.call(b.session, "DOM.setFileInputFiles", map[string]any{"files": []string{path}, "objectId": r.Result.ObjectID}, nil); err != nil {
		return err
	}
	return b.eval(`document.querySelector(`+string(q)+`).dispatchEvent(new Event("change",{bubbles:true}))`, nil)
}
