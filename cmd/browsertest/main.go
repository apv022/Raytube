// Command browsertest drives RayTube's real public pages in headless Chromium (desktop and phone
// viewports) through the Chrome DevTools Protocol, with no Node.js and no extra Go modules.
//
//	go run ./cmd/browsertest logo DIR             # render the logo and favicon at 16 to 96 px
//	go run ./cmd/browsertest probe                # report which codecs this browser plays
//
// The browser is $RAYTUBE_BROWSER, else chromium on PATH.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/apv022/raytube/internal/media"
)

func main() {
	// Media jobs re-run this binary inside their sandbox (see internal/media).
	media.MaybeSandbox()
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "browsertest:", err)
		os.Exit(1)
	}
}

func browserPath() (string, error) {
	if b := os.Getenv("RAYTUBE_BROWSER"); b != "" {
		return b, nil
	}
	for _, n := range []string{"chromium", "chromium-browser", "google-chrome"} {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chromium: set RAYTUBE_BROWSER")
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: browsertest logo DIR | probe | shots | e2e")
	}
	bin, err := browserPath()
	if err != nil {
		return err
	}
	b, err := startBrowser(bin)
	if err != nil {
		return err
	}
	defer b.close()
	switch args[0] {
	case "probe":
		var out map[string]any
		if err := b.eval(`({mse: !!window.MediaSource,
			h264: MediaSource.isTypeSupported('video/mp4; codecs="avc1.64001f,mp4a.40.2"'),
			h264ts: document.createElement('video').canPlayType('video/mp4; codecs="avc1.42E01E"'),
			hlsNative: document.createElement('video').canPlayType('application/vnd.apple.mpegurl'),
			subtle: !!(window.crypto && crypto.subtle)})`, &out); err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	case "logo":
		if len(args) < 2 {
			return errors.New("usage: browsertest logo DIR")
		}
		return logoCheck(b, args[1])
	case "shots":
		return shots(ctx, b, args[1:])
	case "e2e":
		return e2e(ctx, b, args[1:])
	}
	return fmt.Errorf("unknown %q", args[0])
}

func logoCheck(b *browser, dir string) error {
	if err := b.viewport(420, 130, false); err != nil {
		return err
	}
	if err := b.navigate("file://" + dir + "/t.html"); err != nil {
		return err
	}
	if err := b.waitJS(context.Background(), `[...document.images].every(i=>i.complete&&i.naturalWidth>0)`, 10e9); err != nil {
		return err
	}
	return b.screenshot(dir + "/shot.png")
}
