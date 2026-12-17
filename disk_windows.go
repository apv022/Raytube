//go:build windows

package raytube

func diskFree(dir string) int64 { return -1 }
