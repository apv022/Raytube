package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/apv022/raytube"
	"github.com/apv022/raytube/internal/media"
)

// check reports the external tools RayTube uses and their licenses.
func check(ctx context.Context) error {
	t, err := media.Detect(ctx)
	if err != nil {
		fmt.Printf("FFmpeg:   MISSING. %v\n", err)
	} else {
		lic := "LGPL build"
		if t.GPL {
			lic = "GPL build (libx264 is GPL; RayTube runs FFmpeg as a separate program and does not link it)"
		}
		fmt.Printf("FFmpeg:   %s\n          %s, H.264 encoder %s, AAC %v\n          sandbox: %s\n", t.Version, lic, t.Encoder, t.AAC, t.Sandbox)
	}
	m := os.Getenv("RAYTUBE_MEDIAMTX")
	if m == "" {
		m = "mediamtx"
	}
	if p, err := exec.LookPath(m); err != nil {
		fmt.Printf("mediamtx: not found (needed only for livestreams; RayTube is tested with %s, MIT license)\n", raytube.MediaMTXVersion)
	} else {
		out, _ := exec.CommandContext(ctx, p, "--version").CombinedOutput()
		v := strings.TrimSpace(string(out))
		note := ""
		if v != raytube.MediaMTXVersion {
			note = " (RayTube is tested with " + raytube.MediaMTXVersion + ")"
		}
		fmt.Printf("mediamtx: %s %s, MIT license%s\n", p, v, note)
	}
	if err != nil {
		return err
	}
	return nil
}
