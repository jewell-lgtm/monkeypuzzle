.PHONY: build build-server install test test-tmux test-herdr vet lint clean all

BIN_DIR := bin
INSTALL_PATH := $(HOME)/.local/bin
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# version lives in package main (apps/mp), so the linker symbol is main.version.
LDFLAGS := -X main.version=$(VERSION)

all: vet test build

# Every plugins/<name>/ ships as mp-<name>, switched on with `mp plugin enable`.
PLUGINS := $(patsubst plugins/%/main.go,%,$(wildcard plugins/*/main.go))

# Build the CLI, the MCP bridge and the plugins into a shared ./bin, so mp-mcp
# finds the sibling mp and mp finds its sibling plugins.
build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/mp ./apps/mp
	go build -o $(BIN_DIR)/mp-mcp ./apps/mp-mcp
	@for p in $(PLUGINS); do echo "go build -o $(BIN_DIR)/mp-$$p ./plugins/$$p"; go build -o $(BIN_DIR)/mp-$$p ./plugins/$$p || exit 1; done

build-server:
	go build -o $(BIN_DIR)/mp-server ./apps/mp-server

install: build
	mkdir -p $(INSTALL_PATH)
	cp $(BIN_DIR)/mp $(INSTALL_PATH)/mp
	cp $(BIN_DIR)/mp-mcp $(INSTALL_PATH)/mp-mcp
	@for p in $(PLUGINS); do cp $(BIN_DIR)/mp-$$p $(INSTALL_PATH)/mp-$$p; done

test:
	go test ./...

# Tests for the companion tmux plugin (apps/tmux). Pure bash + jq + fzf;
# integration cases skip cleanly when a dependency is missing.
test-tmux:
	bash apps/tmux/test/run.sh

# Same for the herdr plugin (apps/herdr).
test-herdr:
	bash apps/herdr/test/run.sh

vet:
	go vet ./...

lint:
	golangci-lint run

clean:
	rm -rf $(BIN_DIR)
