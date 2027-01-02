package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/apv022/raytube"
	"github.com/apv022/sol/sdk/go/sol"
)

const launcherID = "raytube-studio"

type serviceConfig struct {
	Data  string            `json:"data,omitempty"`
	Allow string            `json:"allow,omitempty"`
	Stamp string            `json:"stamp,omitempty"` // when --allow was given
	Names map[string]string `json:"names,omitempty"` // the owner's devices when installed; RayTube has no right to list them
	Host  string            `json:"host,omitempty"`
	Gate  bool              `json:"gate,omitempty"` // this raytube-studio app lets the owner's devices reach the library at Data
}

// studioApp says whether the config is for the raytube-studio app and not RayTube itself.
func (c serviceConfig) studioApp() bool { return c.Host != "" || c.Gate }

func installedConfig(dir, id string) (cfg serviceConfig) {
	raw, err := os.ReadFile(filepath.Join(dir, "apps", id, "studio-config.json"))
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return serviceConfig{}
	}
	return cfg
}

func service(ctx context.Context, args []string) error {
	if os.Getenv("SOL_APP_TOKEN") != "" {
		return errors.New("run service commands from the owner shell")
	}
	if runtime.GOOS != "linux" {
		return errors.New("managed Studio requires Linux")
	}
	if len(args) == 0 {
		return errors.New("service: expected install, start, status or restart")
	}
	fs := flag.NewFlagSet("service", flag.ContinueOnError)
	data := fs.String("data", "", "existing standalone RayTube data directory")
	allow := fs.String("allow", "", "paired device allowed to launch Studio (name or ID)")
	host := fs.String("host", "", "install a Studio launcher for this paired host (name or ID)")
	launcher := fs.Bool("launcher", false, "manage the paired launcher instead of the host")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || (args[0] != "install" && (*data != "" || *allow != "" || *host != "")) || (*launcher && args[0] == "install") {
		return errors.New("unexpected service arguments")
	}
	id := "raytube"
	if *launcher || *host != "" {
		id = launcherID
	}
	dir := os.Getenv("SOL_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local/share/sol")
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		return errors.New("set SOL_DIR to an initialized Sol profile")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	switch args[0] {
	case "status":
		return serviceStatus(ctx, id)
	case "start", "restart", "install":
	default:
		return errors.New("unknown service command")
	}
	if err := exec.CommandContext(ctx, "sol", "start").Run(); err != nil {
		return errors.New("could not start Sol; check sol status")
	}
	switch args[0] {
	case "install":
		cfg := serviceConfig{}
		if *host != "" {
			if *data != "" || *allow != "" {
				return errors.New("install the launcher separately with --host only")
			}
			var err error
			cfg.Host, err = pairedDevice(ctx, *host)
			if err != nil {
				return err
			}
		} else {
			if *data == "" {
				return errors.New("specify --data with the existing RayTube directory")
			}
			path, err := filepath.Abs(*data)
			if err != nil {
				return err
			}
			cfg.Data, err = filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			// Sol replaces its installation directory on updates. A library
			// inside that directory would be removed during installation.
			apps, err := filepath.EvalSymlinks(filepath.Join(dir, "apps"))
			if err != nil {
				return err
			}
			if rel, err := filepath.Rel(apps, cfg.Data); err != nil || filepath.IsLocal(rel) {
				return errors.New("keep RayTube data outside Sol’s apps directory")
			}
			if st, err := os.Stat(filepath.Join(cfg.Data, "state.json")); err != nil || !st.Mode().IsRegular() {
				return errors.New("no existing RayTube state.json in --data")
			}
			if err := preflightLibrary(dir, cfg.Data); err != nil {
				return err
			}
			if devices, err := listDevices(ctx); err == nil {
				cfg.Names = map[string]string{}
				for _, d := range devices {
					cfg.Names[d.ID] = d.Name
				}
			}
			if *allow != "" {
				cfg.Allow, err = pairedDevice(ctx, *allow)
				if err != nil {
					return err
				}
				cfg.Stamp = time.Now().UTC().Format(time.RFC3339)
			}
		}
		// One raytube-studio app can be both: the way in to this library and the way out to another.
		studio := installedConfig(dir, launcherID)
		if *host != "" {
			studio.Host = cfg.Host
			cfg = studio
		}
		if err := installService(ctx, cfg); err != nil {
			return err
		}
		if *host == "" && (cfg.Allow != "" || studio.Gate) {
			studio.Gate, studio.Data, studio.Allow = true, cfg.Data, cfg.Allow
			if err := installService(ctx, studio); err != nil {
				return err
			}
		}
	case "start":
		if err := serviceStatus(ctx, id); err == nil {
			return nil
		} else if !errors.Is(err, errStopped) {
			break
		}
		fallthrough
	case "restart":
		if err := restartApp(ctx, dir, id); err != nil {
			return err
		}
	}
	for i := 0; i < 30; i++ {
		if err := serviceStatus(ctx, id); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	return fmt.Errorf("%s is not ready; check sol apps and sol logs", id)
}

type ownDevice struct {
	ID, Name string
	This     bool
}

func listDevices(ctx context.Context) (devices []ownDevice, err error) {
	out, err := exec.CommandContext(ctx, "sol", "do", "sol.devices.list", "--json").Output()
	if err != nil || json.Unmarshal(out, &devices) != nil {
		return nil, errors.New("cannot list paired Sol devices")
	}
	return devices, nil
}

func pairedDevice(ctx context.Context, name string) (string, error) {
	devices, err := listDevices(ctx)
	if err != nil {
		return "", err
	}
	id := ""
	for _, d := range devices {
		if !d.This && (d.ID == name || d.Name == name) {
			if id != "" {
				return "", errors.New("ambiguous device name; use a device ID")
			}
			id = d.ID
		}
	}
	if id == "" {
		return "", errors.New("select another paired device from sol do sol.devices.list")
	}
	return id, nil
}

func installService(ctx context.Context, cfg serviceConfig) error {
	bundle, err := os.MkdirTemp("", "raytube-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(bundle)
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	src, err := os.Open(bin)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(bundle, "raytube"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// Studio gates only forward authenticated requests and never run media jobs.
	if offlineBundle != "" && !cfg.studioApp() {
		dir, err := privateTools(bin, "ffmpeg", "ffprobe", "mediamtx")
		if err != nil {
			return err
		}
		if err := copyPrivateRuntime(dir, bundle); err != nil {
			return err
		}
	}
	manifest := raytube.ManifestJSON
	if cfg.studioApp() {
		m, err := sol.ParseManifest(manifest)
		if err != nil {
			return err
		}
		app := sol.Manifest{ID: launcherID, Name: "RayTube Studio", Version: m.Version, Exec: "raytube", Icon: "icon.svg", Scopes: []string{}}
		if cfg.Host != "" { // only a launcher has a page and dials
			app.UI, app.Scopes = "/", []string{"dial"}
		}
		manifest, err = json.Marshal(app)
		if err != nil {
			return err
		}
	}
	settings, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{"app.json": manifest, "studio-config.json": settings, "icon.svg": raytube.IconSVG} {
		if err := os.WriteFile(filepath.Join(bundle, name), b, 0600); err != nil {
			return err
		}
	}
	if err := exec.CommandContext(ctx, "sol", "app", "install", bundle).Run(); err != nil {
		return errors.New("sol app install failed; check sol logs")
	}
	return nil
}

var errStopped = errors.New("stopped")

func serviceStatus(ctx context.Context, id string) error {
	out, err := exec.CommandContext(ctx, "sol", "apps", "--json").Output()
	var apps []struct {
		ID, Version string
		Running     bool
	}
	if err != nil || json.Unmarshal(out, &apps) != nil {
		return errors.New("Sol is unavailable; run raytube service start")
	}
	for _, a := range apps {
		if a.ID != id {
			continue
		}
		if !a.Running {
			return fmt.Errorf("%s %w", id, errStopped)
		}
		if id == "raytube" && exec.CommandContext(ctx, "sol", "do", "raytube.channels", "--json").Run() != nil {
			return errors.New("RayTube is not answering")
		}
		fmt.Printf("%s %s running under Sol\n", id, a.Version)
		return nil
	}
	return fmt.Errorf("%s is not installed", id)
}

// Sol's CLI has no per-app restart verb. Use the documented admin endpoint
// locally only, without restarting other apps or passing a token via argv.
func restartApp(ctx context.Context, dir, id string) error {
	addr, err := os.ReadFile(filepath.Join(dir, "api.url"))
	if err != nil {
		return err
	}
	socket := strings.TrimSpace(string(addr))
	if !strings.HasPrefix(socket, "unix:///") {
		return errors.New("restart requires Sol's private Unix socket")
	}
	token, err := os.ReadFile(filepath.Join(dir, "admin.token"))
	if err != nil {
		return err
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", strings.TrimPrefix(socket, "unix://"))
	}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "POST", "http://sol/admin/v1/apps/"+id+"/restart", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	res, err := tr.RoundTrip(req)
	if err != nil {
		return errors.New("could not reach Sol for restart")
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("Sol refused restart (HTTP %d)", res.StatusCode)
	}
	return nil
}

func readServiceConfig() (serviceConfig, error) {
	var cfg serviceConfig
	path, err := os.Executable()
	if err != nil {
		return cfg, err
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), "studio-config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(raw, &cfg)
	return cfg, err
}

// A re-install stops the prior managed process before replacing its bundle.
// For initial adoption, reject a standalone writer before changing anything.
func preflightLibrary(dir, path string) error {
	if installedConfig(dir, "raytube").Data == path {
		return nil
	}
	lock, err := lockData(path)
	if err != nil {
		return err
	}
	return lock.Close()
}
