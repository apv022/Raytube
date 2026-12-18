//go:build !linux

package main

import "io"

type noLock struct{}

func (noLock) Close() error              { return nil }
func lockData(string) (io.Closer, error) { return noLock{}, nil }
