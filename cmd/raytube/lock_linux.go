package main

import (
	"fmt"
	"os"
	"syscall"
)

// Lock the directory inode even when two paths alias the same library.
func lockData(path string) (*os.File, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock RayTube data; stop any other writer first: %w", err)
	}
	return f, nil
}
