package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/apv022/raytube"
	"github.com/apv022/raytube/internal/standalone"
)

func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	data := fs.String("data", "", "data directory (required)")
	studio := fs.String("studio", "127.0.0.1:8090", "studio address (loopback)")
	public := fs.String("public", "", "public listener address (loopback); also settable in the studio")
	mtx := fs.String("mediamtx", os.Getenv("RAYTUBE_MEDIAMTX"), "path of mediamtx for live ingest")
	socks := fs.String("socks", os.Getenv("RAYTUBE_SOCKS"), "SOCKS5 proxy (Tor) for .onion peers, e.g. socks5h://127.0.0.1:9050")
	_ = fs.Parse(args)
	if *data == "" {
		return errors.New("--data is required")
	}
	lock, err := lockData(*data)
	if err != nil {
		return err
	}
	defer lock.Close()
	n, err := standalone.StartNode(ctx, raytube.Config{Data: *data, Logf: log.Printf, MediaMTX: *mtx, Socks: *socks}, *studio, *public)
	if err != nil {
		return err
	}
	defer n.Stop()
	fmt.Printf("Studio: %s/studio (private token in the data directory, studio.token)\n", n.Studio)
	if n.Public != "" {
		fmt.Printf("public: %s/\n", n.Public)
	}
	<-ctx.Done()
	return nil
}
