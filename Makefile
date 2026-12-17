# RayTube development targets. External tools: see README.md.
GO ?= go
OUT ?= /tmp/raytube-e2e

.PHONY: build check test demo browsertest

build:
	$(GO) build -o raytube ./cmd/raytube

check:
	$(GO) run ./cmd/raytube check

test:
	$(GO) vet ./...
	$(GO) test ./...

demo:
	$(GO) run ./cmd/raytube demo

browsertest:
	$(GO) run ./cmd/browsertest e2e --out $(OUT)
