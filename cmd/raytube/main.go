// Command raytube runs a RayTube node.
//
// Under Sol (SOL_API and SOL_APP_TOKEN set, as `sol app install` arranges), it serves the studio
// on SOL_APP_LISTEN, keeps its data in SOL_APP_DATA and, when the operator turns it on, opens the
// public listener on its own loopback port. Use `sol do raytube.status` and friends from the
// shell there.
//
// By hand:
//
//	raytube demo                  one-command demo: two nodes, a seeded video, a mirror, live
//	raytube serve [flags]         a standalone node with a token-protected studio
//	raytube do ACTION [--k v ...] call a studio action on a standalone node
//	raytube check                 report FFmpeg, the sandbox and mediamtx, with licenses
package main

import (
	"context"
	"fmt"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/apv022/raytube"
	"github.com/apv022/raytube/internal/media"
	"github.com/apv022/sol/sdk/go/sol"
)

var buildVersion = "dev"

func configurePackagedTools() {
	if offlineBundle != "" {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		dir, err := privateTools(exe, "ffmpeg", "ffprobe", "mediamtx")
		if err != nil {
			log.Fatal(err)
		}
		// Honour deliberate standalone overrides. Keep packaged defaults absolute
		// even when the media sandbox constructs a separate, minimal environment.
		for key, name := range map[string]string{"RAYTUBE_FFMPEG": "ffmpeg", "RAYTUBE_FFPROBE": "ffprobe", "RAYTUBE_MEDIAMTX": "mediamtx"} {
			if os.Getenv(key) == "" {
				if err := os.Setenv(key, dir+string(os.PathSeparator)+name); err != nil {
					log.Fatal(err)
				}
			}
		}
		path := dir
		if inherited := os.Getenv("PATH"); inherited != "" {
			path += string(os.PathListSeparator) + inherited
		}
		if err := os.Setenv("PATH", path); err != nil {
			log.Fatal(err)
		}
	}
}

func main() {
	media.MaybeSandbox() // must run first: the media sandbox re-executes this binary
	log.SetFlags(0)
	log.SetPrefix("raytube: ")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if os.Getenv("SOL_API") != "" && len(os.Args) == 1 {
		if err := underSol(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	configurePackagedTools()
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "update":
		if offlineBundle != "" && (len(os.Args) != 3 || os.Args[2] != "--check") {
			err = fmt.Errorf("replace the complete offline package to update RayTube and its private media tools")
		} else {
			err = cliupdate.Run(ctx, "raytube", buildVersion, os.Args[2:], os.Stdout)
		}
	case "version":
		fmt.Printf("{\"version\":%q}\n", buildVersion)
	case "service":
		err = service(ctx, os.Args[2:])
	case "serve":
		err = serve(ctx, os.Args[2:])
	case "demo":
		err = demo(ctx, os.Args[2:])
	case "do":
		err = do(ctx, os.Args[2:])
	case "backup":
		err = backup(os.Args[2:])
	case "restore":
		err = restore(os.Args[2:])
	case "check":
		err = check(ctx)
	case "-h", "--help", "help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `usage:
  raytube update [--check]    standalone CLI only
  raytube demo [--base-port 8080] [--keep DIR] [--stop-origin-after 2m] [--no-live]
  raytube serve --data DIR [--studio 127.0.0.1:8090] [--public 127.0.0.1:8080]
  raytube do ACTION [--key value ...] [--json '{...}'] [--studio URL] [--data DIR]
  raytube backup --data DIR --out FILE [--no-passphrase]    with RayTube stopped
  raytube restore --data NEW_DIR FILE
  raytube service install --data DIR [--allow PAIRED_DEVICE]
  raytube service install --host PAIRED_HOST
  raytube service start|status|restart [--launcher]
  raytube check
Under Sol, Sol starts raytube itself; use 'sol do raytube.<action>' there.
`)
}

func underSol(ctx context.Context) error {
	api, err := sol.FromEnv()
	if err != nil {
		return err
	}
	_ = os.Unsetenv("SOL_APP_TOKEN")
	data := os.Getenv("SOL_APP_DATA")
	if data == "" {
		return fmt.Errorf("SOL_APP_DATA is not set")
	}
	cfg, err := readServiceConfig()
	if err != nil {
		return err
	}
	if cfg.Host != "" || cfg.Gate {
		me, err := api.WhoAmI(ctx)
		if err != nil {
			return err
		}
		if me.App.ID != launcherID {
			return fmt.Errorf("wrong Sol app for Studio launcher")
		}
		return sol.Serve(ctx, api, studioGate(cfg.Data, pairedLauncher(api, me.Person.ID, cfg.Host)))
	}
	configurePackagedTools()
	if cfg.Data != "" {
		data = cfg.Data
		if _, err := os.Stat(data + "/state.json"); err != nil {
			return fmt.Errorf("managed data unavailable: %w", err)
		}
	}
	lock, err := lockData(data)
	if err != nil {
		return err
	}
	defer lock.Close()
	app, err := raytube.New(raytube.Config{Data: data, API: api, Logf: log.Printf,
		MediaMTX: os.Getenv("RAYTUBE_MEDIAMTX"), Socks: os.Getenv("RAYTUBE_SOCKS"), Editor: cfg.Allow, EditorSeed: cfg.Stamp, DeviceNames: cfg.Names})
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	defer app.Stop()
	if cfg.Data != "" {
		if err := serveGateSocket(ctx, data, cfg.Allow != "", app.StudioHandler()); err != nil {
			return err
		}
	}
	return sol.Serve(ctx, api, pairedHost(app.StudioHandler(), cfg.Allow))
}
