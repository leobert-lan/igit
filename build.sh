#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

# Ensure /usr/local/go/bin is checked if go is not yet in PATH
if ! command -v go >/dev/null 2>&1 && [ -x /usr/local/go/bin/go ]; then
    export PATH="/usr/local/go/bin:$PATH"
fi

if ! command -v go >/dev/null 2>&1; then
    echo "[x] 未找到 go，请先在当前 Linux 主机上安装 Go 并将其加入 PATH"
    echo "    https://go.dev/dl/"
    exit 1
fi

VERSION="0.2.0"
if command -v git >/dev/null 2>&1; then
    GIT_VER="$(git describe --tags --always --dirty 2>/dev/null || true)"
    if [ -n "$GIT_VER" ]; then
        VERSION="$GIT_VER"
    fi
fi

echo "[*] Go 版本: $(go version)"
echo "[*] 目标平台: $(uname -s)/$(uname -m)"
echo "[*] 构建版本: $VERSION"

CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o igit .
echo "[ok] 已生成 $(pwd)/igit"

INSTALL_DIR="$HOME/.local/bin"
mkdir -p "$INSTALL_DIR"
install -m 755 igit "$INSTALL_DIR/igit"
echo "[ok] 已安装到 $INSTALL_DIR/igit"

# Configure PATH in ~/.bashrc if not already present
SHELL_RC="$HOME/.bashrc"
PATH_LINE='export PATH="$HOME/.local/bin:$PATH"'

if [[ ":$PATH:" != *":$INSTALL_DIR:"* ]]; then
    if [ ! -f "$SHELL_RC" ] || ! grep -Fq "$INSTALL_DIR" "$SHELL_RC"; then
        {
            echo ""
            echo "# Added by igit build.sh"
            echo "$PATH_LINE"
        } >> "$SHELL_RC"
        echo "[ok] 已将 $INSTALL_DIR 写入 $SHELL_RC"
    else
        echo "[i] $SHELL_RC 已包含 $INSTALL_DIR"
    fi
    echo "[!] 请执行以下命令使当前终端生效:"
    echo "    source $SHELL_RC"
else
    echo "[ok] $INSTALL_DIR 已在当前 PATH 中，可直接使用 igit"
fi
