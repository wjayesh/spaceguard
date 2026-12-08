.PHONY: build test install clean

BIN_DIR ?= $(HOME)/.local/bin

build:
	go build -o ./bin/spaceguard ./cmd/spaceguard

test:
	go test -v -count=1 ./...

install: build
	mkdir -p $(BIN_DIR)
	cp ./bin/spaceguard $(BIN_DIR)/spaceguard
	chmod +x $(BIN_DIR)/spaceguard

clean:
	rm -rf ./bin
