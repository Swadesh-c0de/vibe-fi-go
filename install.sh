#!/usr/bin/env bash
# ==============================================================================
# Vibe-Fi v2 (Go Edition) Universal Installer
# Fast, clean, modern music player for terminal
# Supports instant pre-built binary installation or source build
# ==============================================================================

set -eo pipefail

REPO="Swadesh-c0de/vibe-fi-go"

# ANSI Color Codes
CYAN='\033[0;36m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
BOLD='\033[1m'
NC='\033[0m' # No Color

echo -e "${CYAN}======================================${NC}"
echo -e "${CYAN}${BOLD}     Vibe-Fi v2 (Go Edition)${NC}"
echo -e "${CYAN}======================================${NC}"
echo ""

# Parse Command-Line Options
FORCE_BUILD=false
GLOBAL_INSTALL=false
UNINSTALL=false
VERSION="latest"
NO_DEPS=false

while [[ $# -gt 0 ]]; do
    case "$1" in
        --build|-b)
            FORCE_BUILD=true
            shift
            ;;
        --global|--system|-g)
            GLOBAL_INSTALL=true
            shift
            ;;
        --uninstall|-u)
            UNINSTALL=true
            shift
            ;;
        --version|-v)
            if [ "$#" -lt 2 ] || [[ "$2" == -* ]]; then
                echo "Error: --version requires a release tag." >&2
                exit 2
            fi
            VERSION="$2"
            shift 2
            ;;
        --no-deps)
            NO_DEPS=true
            shift
            ;;
        --help|-h)
            echo "Usage: ./install.sh [OPTIONS]"
            echo ""
            echo "Options:"
            echo "  --global, -g    Install system-wide to /usr/local/bin"
            echo "  --build, -b     Force building from source"
            echo "  --version, -v   Specify release tag to install (e.g. v2.0.0)"
            echo "  --no-deps       Skip automatic runtime dependency checks"
            echo "  --uninstall, -u Remove vibe binary"
            echo "  --help, -h      Show this help message"
            exit 0
            ;;
        *)
            shift
            ;;
    esac
done

# Detect Operating System & CPU Architecture
RAW_OS="$(uname -s)"
RAW_ARCH="$(uname -m)"

case "$RAW_OS" in
    Linux)
        OS="linux"
        ;;
    Darwin)
        OS="darwin"
        ;;
    *)
        echo -e "${RED}Unsupported Operating System: ${RAW_OS}${NC}"
        exit 1
        ;;
esac

case "$RAW_ARCH" in
    x86_64|amd64)
        ARCH="amd64"
        ;;
    arm64|aarch64)
        ARCH="arm64"
        ;;
    *)
        echo -e "${RED}Unsupported Architecture: ${RAW_ARCH}${NC}"
        exit 1
        ;;
esac

echo -e "  [✔] Platform: ${RAW_OS} (${ARCH})"

# Determine Installation Directory
if [ "$GLOBAL_INSTALL" = true ] || [ "$EUID" -eq 0 ]; then
    TARGET_DIR="/usr/local/bin"
else
    TARGET_DIR="${HOME}/.local/bin"
fi

if [ "$UNINSTALL" = true ]; then
    echo -e "${YELLOW}Uninstalling Vibe-Fi...${NC}"
    rm -f "${TARGET_DIR}/vibe"
    rm -f "${HOME}/.local/bin/vibe" 2>/dev/null || true
    echo -e "${GREEN}[✔] Removed vibe executable.${NC}"
    echo ""
    echo -e "To purge user config, playlists, and cache, run:"
    echo -e "  ${CYAN}rm -rf ~/.vibe-fi${NC}"
    exit 0
fi

TMP_DIR="$(mktemp -d)"
INSTALL_AS=()
if [ "$GLOBAL_INSTALL" = true ] && [ "$EUID" -ne 0 ]; then
    INSTALL_AS=(sudo)
fi
STAGED_BINARY=""
cleanup() {
    if [ -n "$STAGED_BINARY" ]; then
        "${INSTALL_AS[@]}" rm -f "$STAGED_BINARY"
    fi
    rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

CANDIDATE=""

# Method 1: Pre-built Binary Download (Fast, zero dependencies needed)
if [ "$FORCE_BUILD" = false ]; then
    if [ "$VERSION" = "latest" ]; then
        DOWNLOAD_URL="https://github.com/${REPO}/releases/latest/download/vibe-${OS}-${ARCH}.tar.gz"
    else
        DOWNLOAD_URL="https://github.com/${REPO}/releases/download/${VERSION}/vibe-${OS}-${ARCH}.tar.gz"
    fi

    echo -e "${BOLD}:: Checking for pre-built binary (${OS}-${ARCH})...${NC}"

    DOWNLOAD_CMD=""
    if command -v curl >/dev/null 2>&1; then
        DOWNLOAD_CMD="curl -fsSL"
    elif command -v wget >/dev/null 2>&1; then
        DOWNLOAD_CMD="wget -qO-"
    fi

    if [ -n "$DOWNLOAD_CMD" ]; then
        if $DOWNLOAD_CMD "${DOWNLOAD_URL}" 2>/dev/null | tar -xz -C "${TMP_DIR}" 2>/dev/null; then
            if [ -f "${TMP_DIR}/vibe" ]; then
                echo -e "${GREEN}Downloaded pre-built binary successfully!${NC}"

                CANDIDATE="${TMP_DIR}/vibe"
            fi
        fi
    fi

    if [ -z "$CANDIDATE" ]; then
        echo -e "  ${YELLOW}[i] Pre-built release not found or network unavailable.${NC}"
    fi
fi

# Method 2: Build from Source (Fallback or if --build is specified)
if [ -z "$CANDIDATE" ]; then
    if [ ! -f "cmd/vibe/main.go" ]; then
        echo -e "${RED}Error: Cannot build from source because source files are not present.${NC}"
        echo "Please clone the repository first:"
        echo "  git clone https://github.com/${REPO}.git"
        echo "  cd vibe-fi-go && ./install.sh"
        exit 1
    fi

    if [ "$VERSION" != "latest" ] && [ "$(git describe --tags --exact-match 2>/dev/null || true)" != "$VERSION" ]; then
        echo "Error: no binary for $VERSION. Check out that exact Git tag to build it from source." >&2
        exit 1
    fi

    echo -e "${BOLD}:: Building from source...${NC}"

    if ! command -v go >/dev/null 2>&1; then
        echo -e "${RED}Error: Go compiler is not installed.${NC}"
        GO_MINIMUM="$(awk '$1 == "go" { print $2; exit }' go.mod)"
        echo "Please install Go ${GO_MINIMUM}+ from https://go.dev/dl/"
        exit 1
    fi

    # On macOS, export Homebrew pkg-config paths
    if [ "$OS" = "darwin" ]; then
        if [ -d "/opt/homebrew/lib/pkgconfig" ]; then
            export PKG_CONFIG_PATH="/opt/homebrew/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
        fi
        if [ -d "/usr/local/lib/pkgconfig" ]; then
            export PKG_CONFIG_PATH="/usr/local/lib/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"
        fi
    fi

    mkdir -p build
    if CGO_CFLAGS_ALLOW="${CGO_CFLAGS_ALLOW:-^-fno-strict-overflow$}" \
        go build -ldflags="-s -w" -o build/vibe ./cmd/vibe; then
        CANDIDATE="build/vibe"
    else
        echo -e "${RED}Build from source failed.${NC}"
        exit 1
    fi
fi

# The existing installation is replaced after the candidate runs successfully.
if ! "$CANDIDATE" --version >/dev/null 2>&1; then
    if [ "$NO_DEPS" = false ]; then
        echo ""
        echo -e "${YELLOW}:: Notice: Runtime dependency 'libmpv' is missing.${NC}"

        SUDO=""
        if [ "$EUID" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
            SUDO="sudo"
        fi

        AUTO_INSTALLED=false
        if [ "$OS" = "darwin" ] && command -v brew >/dev/null 2>&1; then
            echo -e "${CYAN}:: Installing mpv via Homebrew...${NC}"
            if brew install mpv; then
                AUTO_INSTALLED=true
            fi
        elif [ "$EUID" -eq 0 ] || [ -n "$SUDO" ]; then
            if command -v apt-get >/dev/null 2>&1; then
                echo -e "${CYAN}:: Installing libmpv via apt...${NC}"
                if $SUDO apt-get update -qq && ($SUDO apt-get install -y --no-install-recommends libmpv2 2>/dev/null || $SUDO apt-get install -y --no-install-recommends mpv 2>/dev/null); then
                    AUTO_INSTALLED=true
                fi
            elif command -v pacman >/dev/null 2>&1; then
                echo -e "${CYAN}:: Installing mpv via pacman...${NC}"
                if $SUDO pacman -S --needed --noconfirm mpv; then
                    AUTO_INSTALLED=true
                fi
            elif command -v dnf >/dev/null 2>&1; then
                echo -e "${CYAN}:: Installing mpv-libs via dnf...${NC}"
                if $SUDO dnf install -y mpv-libs 2>/dev/null || $SUDO dnf install -y mpv 2>/dev/null; then
                    AUTO_INSTALLED=true
                fi
            elif command -v zypper >/dev/null 2>&1; then
                echo -e "${CYAN}:: Installing libmpv2 via zypper...${NC}"
                if $SUDO zypper install -y libmpv2 2>/dev/null || $SUDO zypper install -y mpv 2>/dev/null; then
                    AUTO_INSTALLED=true
                fi
            elif command -v apk >/dev/null 2>&1; then
                echo -e "${CYAN}:: Installing mpv-libs via apk...${NC}"
                if $SUDO apk add mpv-libs 2>/dev/null; then
                    AUTO_INSTALLED=true
                fi
            fi
        fi

        if [ "$AUTO_INSTALLED" = true ]; then
            echo -e "${GREEN}[✔] Successfully installed libmpv.${NC}"
        else
            echo -e "${YELLOW}[!] Action Required: Install libmpv using your package manager:${NC}"
            if command -v apt-get >/dev/null 2>&1; then
                echo -e "    ${BOLD}apt update && apt install -y libmpv2${NC} (or mpv)"
            elif command -v pacman >/dev/null 2>&1; then
                echo -e "    ${BOLD}sudo pacman -S mpv${NC}"
            elif command -v dnf >/dev/null 2>&1; then
                echo -e "    ${BOLD}sudo dnf install mpv-libs${NC}"
            elif command -v zypper >/dev/null 2>&1; then
                echo -e "    ${BOLD}sudo zypper install libmpv2${NC}"
            elif command -v apk >/dev/null 2>&1; then
                echo -e "    ${BOLD}apk add mpv-libs${NC}"
            elif [ "$OS" = "darwin" ]; then
                echo -e "    ${BOLD}brew install mpv${NC}"
            else
                echo -e "    ${BOLD}Please install libmpv / mpv for your system.${NC}"
            fi
            echo ""
        fi
    fi
    if ! "$CANDIDATE" --version >/dev/null; then
        echo "Error: the Vibe-Fi binary could not run. Installation failed." >&2
        exit 1
    fi
fi

if [ -d "$TARGET_DIR/vibe" ]; then
    echo "Error: $TARGET_DIR/vibe is a directory." >&2
    exit 1
fi
"${INSTALL_AS[@]}" mkdir -p "$TARGET_DIR"
STAGED_BINARY="$("${INSTALL_AS[@]}" mktemp "$TARGET_DIR/.vibe-install.XXXXXX")"
"${INSTALL_AS[@]}" install -m 755 "$CANDIDATE" "$STAGED_BINARY"
if ! "$STAGED_BINARY" --version >/dev/null; then
    echo "Error: the staged Vibe-Fi binary could not run." >&2
    exit 1
fi
"${INSTALL_AS[@]}" mv -f "$STAGED_BINARY" "$TARGET_DIR/vibe"
STAGED_BINARY=""
echo -e "${GREEN}Installed:${NC} ${TARGET_DIR}/vibe"

if [ "$TARGET_DIR" = "${HOME}/.local/bin" ]; then
    if [[ ":$PATH:" != *":${TARGET_DIR}:"* ]]; then
        echo ""
        echo -e "${YELLOW}Note:${NC} ${TARGET_DIR} is not in your \$PATH."
        echo "Add the following line to your ~/.bashrc or ~/.zshrc:"
        echo -e "  ${BOLD}export PATH=\"\$HOME/.local/bin:\$PATH\"${NC}"
    fi

    echo ""
    echo -e "To install system-wide to /usr/local/bin, run:"
    echo -e "  ${BOLD}./install.sh --global${NC}"
fi

echo ""
echo -e "${GREEN}${BOLD}Done!${NC} Run '${CYAN}vibe${NC}' to start listening."
