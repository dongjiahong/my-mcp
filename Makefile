BINARY_NAME := my-mcp
INSTALL_DIR := $(HOME)/.local/bin
LDFLAGS := -s -w

.PHONY: all build test install clean smoke

all: test build

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o ./$(BINARY_NAME) ./cmd/my-mcp

test:
	go test -v ./...

install: build
	mkdir -p $(INSTALL_DIR)
	rm -f $(INSTALL_DIR)/$(BINARY_NAME)
	cp ./$(BINARY_NAME) $(INSTALL_DIR)/$(BINARY_NAME)
	@echo "Installed to $(INSTALL_DIR)/$(BINARY_NAME)"

clean:
	rm -f ./$(BINARY_NAME)
	go clean -cache

smoke: build
	@printf '%s\n%s\n' \
		'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}' \
		'{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run_command","arguments":{"command":"echo smoke_ok"}}}' \
		| ./$(BINARY_NAME)
