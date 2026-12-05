BINARY  := aletheia
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test install lint clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/aletheia

test:
	go test -race -count=1 ./...

install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/aletheia

vet:
	go vet ./...

clean:
	rm -rf bin/
