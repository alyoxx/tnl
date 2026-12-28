BINARY := tnl
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build build-all test clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(BINARY) ./cmd/tnl

build-all:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tnl-linux-amd64 ./cmd/tnl
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o dist/tnl-linux-arm64 ./cmd/tnl
	cd dist && sha256sum tnl-linux-amd64 tnl-linux-arm64 > SHA256SUMS

test:
	go test -race ./...

clean:
	rm -rf bin dist
