package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/raytube/internal/standalone"
)

// demo is the one-command demo: two nodes on loopback with ephemeral data, a generated
// (original, redistributable) test clip with captions published on the origin, a second node
// that follows and mirrors the channel, and, when mediamtx is installed, a livestream fed by
// FFmpeg with chat. Everything is deleted on exit unless --keep is given.
func demo(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	base := fs.Int("base-port", 8080, "origin public port; mirror public is +1, studios +10 and +11, RTMP +855 (1935 by default)")
	keep := fs.String("keep", "", "keep the demo data in this directory instead of a temporary one")
	stopAfter := fs.Duration("stop-origin-after", 0, "close the origin's public listener after this long, to show playback from the mirror")
	noLive := fs.Bool("no-live", false, "skip the livestream")
	mtx := fs.String("mediamtx", os.Getenv("RAYTUBE_MEDIAMTX"), "path of mediamtx (default: look on PATH)")
	seconds := fs.Int("clip-seconds", 30, "length of the generated clip")
	_ = fs.Parse(args)
	root := *keep
	if root == "" {
		var err error
		if root, err = os.MkdirTemp("", "raytube-demo-"); err != nil {
			return err
		}
		defer os.RemoveAll(root)
	}
	fmt.Printf("RayTube demo, data in %s\n", root)
	var publisher string
	if offlineBundle != "" && !*noLive {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		dir, err := privateTools(exe, "ffmpeg-rtmp")
		if err != nil {
			return err
		}
		// The offline processing binary has no network support. Only the
		// explicit demo publishes the synthetic loopback stream.
		publisher = filepath.Join(dir, "ffmpeg-rtmp")
	}
	d, err := standalone.SetupDemo(ctx, standalone.DemoOptions{Publisher: publisher, Root: root, BasePort: *base, MediaMTX: *mtx, NoLive: *noLive,
		Seconds: *seconds, Logf: log.Printf, Progress: os.Stdout})
	if err != nil {
		return err
	}
	defer d.Close()
	if d.LiveErr != nil {
		fmt.Printf("Live skipped: %v\n", d.LiveErr)
	}
	o, m := d.Origin, d.Mirror
	fmt.Printf(`
Ready. Open these in any browser (no account needed to watch):

  Watch on the origin   %s
  Watch on the mirror   %s
  Channel page          %s/c/%s
  Search                %s/search?q=tone
`, d.WatchURL(o), d.WatchURL(m), o.Public, d.Channel, m.Public)
	if u := d.LiveURL(); u != "" {
		srv, key := d.RTMP()
		fmt.Printf("  Live with chat        %s\n  (ingest: OBS server %s, stream key %s...)\n", u, srv, key)
	}
	fmt.Printf(`
Studios (your own devices only; the link carries a token):

  Origin studio         %s/studio?token=%s
  Mirror studio         %s/studio?token=%s

CLI example:            raytube do raytube.videos --studio %s --data %s

RayTube binds loopback only: to watch from a phone, put Tor (Sol's onion publisher) or an HTTPS
proxy in front of the public port. Ctrl-C ends the demo%s.
`, o.Studio, o.Token, m.Studio, m.Token, o.Studio, filepath.Join(root, "origin"),
		map[bool]string{true: " and deletes its data", false: ""}[*keep == ""])
	if *stopAfter > 0 {
		go func() {
			select {
			case <-time.After(*stopAfter):
				d.StopOrigin()
				fmt.Printf("\nOrigin public listener closed. Players switch to the mirror: %s\n", d.WatchURL(m))
			case <-ctx.Done():
			}
		}()
	}
	<-ctx.Done()
	fmt.Println("\nStopping...")
	return nil
}
