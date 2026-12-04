BINARY_NAME=vibe
BUILD_DIR=build
INSTALL_DIR=$(HOME)/.local/bin
GO_LDFLAGS ?=

# Ubuntu's mpv.pc can emit this exact flag, which older Go releases reject.
export CGO_CFLAGS_ALLOW ?= ^-fno-strict-overflow$$

ifeq ($(shell uname -s),Darwin)
export PKG_CONFIG_PATH := $(shell sh scripts/macos-pkg-config-path.sh)
endif

.PHONY: all build clean run test vet install uninstall

all: build

build:
	@mkdir -p $(BUILD_DIR)
	go build -ldflags "$(GO_LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/vibe

run: build
	./$(BUILD_DIR)/$(BINARY_NAME)

test:
	go test -v ./...

vet:
	go vet ./...

install: build
	@mkdir -p $(INSTALL_DIR)
	install -m 755 $(BUILD_DIR)/$(BINARY_NAME) $(INSTALL_DIR)/$(BINARY_NAME)
	@echo "Installed $(BINARY_NAME) to $(INSTALL_DIR)/$(BINARY_NAME)"

uninstall:
	rm -f $(INSTALL_DIR)/$(BINARY_NAME)
	@echo "Removed $(INSTALL_DIR)/$(BINARY_NAME)"

clean:
	rm -rf $(BUILD_DIR)
