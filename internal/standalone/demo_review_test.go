package standalone

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDemoPublisherEarlyExit(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	d := Demo{Stream: "synthetic", ffmpeg: tool}
	for i := 0; i < 2; i++ {
		if err := d.StartPublisher(context.Background()); err != nil {
			t.Fatal(err)
		}
		select {
		case <-d.publisherDone:
		case <-time.After(4 * time.Second):
			t.Fatal("early publisher exit was missed")
		}
	}
	d.StopPublisher()
	d.StopPublisher()
	d.LiveErr = errors.New("absent live input")
	if d.LiveURL() != "" {
		t.Fatal("failed demo advertised a broken URL")
	}
}
