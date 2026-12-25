package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPairedStudio exercises real Sol app supervision and the Sol Home tile.
// Opt in with RAYTUBE_TEST_SOL=1. No existing profile, service or browser is used.
func TestPairedStudio(t *testing.T) {
	if os.Getenv("RAYTUBE_TEST_SOL") != "1" {
		t.Skip("requires Sol, Chromium and FFmpeg")
	}
	root := t.TempDir()
	host, client, data := filepath.Join(root, "host"), filepath.Join(root, "client"), filepath.Join(root, "library")
	rt := filepath.Join(root, "raytube")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := exec.CommandContext(ctx, "go", "build", "-o", rt, "../raytube").Run(); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"SOL_API", "SOL_APP_TOKEN", "SOL_AGENT_KEY", "SOL_APP_DATA", "SOL_APP_LISTEN"} {
		t.Setenv(k, "")
	}
	run := func(dir, bin string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "SOL_DIR="+dir)
		b, err := cmd.Output()
		if err != nil {
			why := ""
			if x := (*exec.ExitError)(nil); errors.As(err, &x) {
				why = string(x.Stderr)
			}
			t.Fatalf("%s %s failed: %v %s", filepath.Base(bin), args[0], err, why)
		}
		return strings.TrimSpace(string(b))
	}
	addr := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().String()
	}
	ui := addr()
	start := func(dir, name string, opts ...string) {
		run(dir, "sol", append([]string{"init", "--device", name, "--files", dir + "-files", "--listen", addr(), "--transport", "clearnet"}, opts...)...)
		run(dir, "sol", "start")
		t.Cleanup(func() { _ = exec.Command("sol", "stop", "--dir", dir).Run() })
	}
	start(host, "StudioHost", "--name", "Test", "--ui", addr())
	start(client, "Laptop", "--join", "--ui", ui)
	run(client, "sol", "pair", run(host, "sol", "invite", "--join"))
	t.Log("paired two disposable Sol nodes")
	port := addr()
	fg := exec.CommandContext(ctx, rt, "serve", "--data", data, "--studio", port)
	if err := fg.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if fg.ProcessState == nil {
			_ = fg.Process.Signal(os.Interrupt)
			_ = fg.Wait()
		}
	}()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(data, "studio.token")); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	run(host, rt, "do", "channel.create", "--data", data, "--studio", "http://"+port, "--handle", "retained", "--name", "Retained channel")
	busy := exec.CommandContext(ctx, rt, "service", "install", "--data", data)
	busy.Env = append(os.Environ(), "SOL_DIR="+host)
	if err := busy.Run(); err == nil {
		t.Fatal("adopted a live standalone writer")
	}
	if err := fg.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := fg.Wait(); err != nil {
		t.Fatal(err)
	}
	run(host, rt, "service", "install", "--data", data)
	run(client, rt, "service", "install", "--host", "StudioHost")
	path, err := browserPath()
	if err != nil {
		t.Fatal(err)
	}
	b, err := startBrowser(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	wait := func(expr string) {
		t.Helper()
		if err := b.waitJS(ctx, expr, 15*time.Second); err != nil {
			page, _ := js[string](b, "document.title+' '+location.pathname+' '+document.body.innerText.slice(0,600)+' '+[...document.querySelectorAll('a.app')].map(a=>a.href).join(' ')")
			t.Fatalf("%s: %v", page, err)
		}
	}
	click := func(selector string) {
		t.Helper()
		wait(fmt.Sprintf("!!document.querySelector(%q)", selector))
		if err := b.eval(fmt.Sprintf("document.querySelector(%q).click()", selector), nil); err != nil {
			t.Fatal(err)
		}
	}
	launch := func() {
		if err := b.navigate("http://" + strings.Replace(ui, "127.0.0.1", "localhost", 1) + "/"); err != nil {
			t.Fatal(err)
		}
		click(`a[href^="http://raytube-studio.localhost:"]`)
		wait(`location.pathname==="/studio" && location.search===""`)
	}
	launch()
	wait(`document.body.innerText.includes("Studio unavailable")`)
	t.Log("paired but unapproved launcher denied")
	run(host, rt, "service", "install", "--data", data, "--allow", "Laptop")
	run(host, rt, "service", "status")
	run(host, rt, "service", "restart")
	run(client, rt, "service", "restart", "--launcher")
	run(host, "sol", "stop")
	run(host, rt, "service", "start")
	for i := 0; i < 60; i++ {
		var ds []struct {
			Name   string
			Online bool
		}
		if err := json.Unmarshal([]byte(run(client, "sol", "do", "sol.devices.list", "--json")), &ds); err != nil {
			t.Fatal(err)
		}
		online := false
		for _, d := range ds {
			if d.Name == "StudioHost" && d.Online {
				online = true
			}
		}
		if online {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	open := time.Now()
	for launch(); ; launch() { // Sol reports the host online a moment before it has started its apps
		if err := b.waitJS(ctx, `!!document.querySelector("a[data-id=channels]")`, 3*time.Second); err == nil {
			break
		} else if time.Since(open) > 40*time.Second {
			t.Logf("host: %s", run(host, rt, "service", "status"))
			t.Fatalf("Studio never came back after the restart: %v", err)
		}
	}
	t.Logf("Studio opened %.0f s after the host came online", time.Since(open).Seconds())
	click(`a[data-id=channels]`)
	wait(`document.querySelector("#main").innerText.includes("Retained channel") && document.querySelector("main").innerText.includes("@retained")`)
	if err := b.eval(`document.querySelector("[placeholder=handle]").value="paired";document.querySelector("[placeholder=Name]").value="Paired write";document.querySelector("[placeholder=handle]").form.requestSubmit()`, nil); err != nil {
		t.Fatal(err)
	}
	wait(`document.querySelector("main").innerText.includes("@paired")`)
	if !strings.Contains(run(host, "sol", "do", "raytube.channels", "--json"), "Paired write") {
		t.Fatal("write missing on host")
	}
	click(`a[href="/watch"]`)
	wait(`document.body.hasAttribute("data-sol-watch")`)
	click(`a[href="/studio"]`)
	wait(`document.querySelector("main h1")?.textContent==="Videos"`)
	// Turn the laptop off under This node, Devices. The switch must take effect at its next request.
	if err := b.eval(`location.hash="#/devices"`, nil); err != nil {
		t.Fatal(err)
	}
	wait(`[...document.querySelectorAll("#main .ui-setting")].some(r=>r.textContent.includes("Laptop")&&r.querySelector("input"))`)
	if err := b.eval(`[...document.querySelectorAll("#main .ui-setting")].find(r=>r.textContent.includes("Laptop")).querySelector("input").click()`, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if i == 50 {
			t.Fatal("the switch for the laptop did nothing")
		}
		if out := run(host, "sol", "do", "raytube.devices", "--json"); strings.Contains(strings.ReplaceAll(out, " ", ""), `"name":"Laptop","this":false,"edits":false`) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := b.navigate("http://raytube-studio." + strings.Replace(ui, "127.0.0.1", "localhost", 1) + "/studio"); err != nil {
		t.Fatal(err)
	}
	wait(`!document.querySelector("a[data-id=channels]") && document.readyState==="complete" && document.body.innerText.length>20`)
	page, _ := js[string](b, "document.body.innerText")
	t.Logf("turned off in the Studio, the laptop sees: %q", page)
	run(host, rt, "service", "install", "--data", data, "--allow", "Laptop")
	if err := b.navigate("http://raytube-studio." + strings.Replace(ui, "127.0.0.1", "localhost", 1) + "/studio"); err != nil {
		t.Fatal(err)
	}
	wait(`!!document.querySelector("a[data-id=channels]")`)
	run(host, rt, "service", "install", "--data", data)
	if err := b.navigate("http://raytube-studio." + strings.Replace(ui, "127.0.0.1", "localhost", 1) + "/studio"); err != nil {
		t.Fatal(err)
	}
	wait(`!document.querySelector("a[data-id=channels]") && /Studio unavailable|isn't running/.test(document.body.innerText)`)
	t.Log("a device taken off the list is refused at once")
	t.Log("restarted apps and background host, opened Studio from Sol Home, read original library and wrote through paired UI")
}
