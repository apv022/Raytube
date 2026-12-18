package main

import (
	"context"
	"encoding/json"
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
			t.Fatalf("%s %s failed: %v", filepath.Base(bin), args[0], err)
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
			title, _ := js[string](b, "document.title")
			t.Fatalf("%s: %v", title, err)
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
		click(`a.app[href^="http://raytube-studio.localhost:"]`)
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
	launch()
	click(`a[data-id=channels]`)
	wait(`document.querySelector("main").innerText.includes("Retained channel @retained")`)
	if err := b.eval(`document.querySelector("[placeholder=handle]").value="paired";document.querySelector("[placeholder=Name]").value="Paired write";document.querySelector("main form").requestSubmit()`, nil); err != nil {
		t.Fatal(err)
	}
	wait(`document.querySelector("main").innerText.includes("Paired write @paired")`)
	if !strings.Contains(run(host, "sol", "do", "raytube.channels", "--json"), "Paired write") {
		t.Fatal("write missing on host")
	}
	click(`a[href="/watch"]`)
	wait(`document.body.hasAttribute("data-sol-watch")`)
	click(`a[href="/studio"]`)
	wait(`document.querySelector("main h1")?.textContent==="Videos"`)
	t.Log("restarted apps and background host, opened Studio from Sol Home, read original library and wrote through paired UI")
}
