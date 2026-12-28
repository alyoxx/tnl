#!/usr/bin/env bash
set -euo pipefail

REPO="alyoxx/tnl"
BIN_DIR="/usr/local/bin"
BIN_PATH="${BIN_DIR}/tnl"
SERVICE_PATH="/etc/systemd/system/tnl.service"

need_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "Error: required command '$1' is not installed." >&2
    exit 1
  fi
}

need_cmd curl
need_cmd sha256sum
need_cmd systemctl

OS="$(uname -s)"
if [[ "$OS" != "Linux" ]]; then
  echo "Error: tnl installer targets Linux (detected: $OS)." >&2
  exit 1
fi

RAW_ARCH="$(uname -m)"
case "$RAW_ARCH" in
  x86_64|amd64)
    ARCH="amd64"
    ;;
  aarch64|arm64)
    ARCH="arm64"
    ;;
  *)
    echo "Error: unsupported architecture '$RAW_ARCH' (supported: x86_64, aarch64)." >&2
    exit 1
    ;;
esac

SUDO=""
if [[ "${EUID}" -ne 0 ]]; then
  if command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  else
    echo "Error: please run as root or install sudo." >&2
    exit 1
  fi
fi

ASSET="tnl-linux-${ARCH}"
BASE_URL="https://github.com/${REPO}/releases/latest/download"
TMP_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

echo "==> Downloading ${ASSET} and SHA256SUMS..."
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}"
curl -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"

echo "==> Verifying SHA256 checksum..."
(
  cd "$TMP_DIR"
  grep -E "(\s|\*)${ASSET}$" SHA256SUMS | sha256sum -c -
)

echo "==> Installing tnl to ${BIN_PATH}..."
$SUDO install -d "$BIN_DIR"
$SUDO install -m 0755 "${TMP_DIR}/${ASSET}" "$BIN_PATH"

TARGET_USER="${SUDO_USER:-$(id -un)}"
TARGET_HOME="$(getent passwd "$TARGET_USER" | cut -d: -f6 || echo "/root")"

echo "==> Installing systemd unit at ${SERVICE_PATH}..."
UNIT_TMP="${TMP_DIR}/tnl.service"
cat > "$UNIT_TMP" <<EOF
[Unit]
Description=tnl Cloudflare Tunnel Controller
Documentation=https://github.com/${REPO}
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${TARGET_USER}
Environment=HOME=${TARGET_HOME}
Environment=TNL_LISTEN=127.0.0.1:8787
ExecStart=${BIN_PATH} serve
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF

$SUDO install -m 0644 "$UNIT_TMP" "$SERVICE_PATH"
$SUDO systemctl daemon-reload
$SUDO systemctl enable --now tnl

echo
echo "tnl installed and running!"
echo "  Dashboard : http://127.0.0.1:8787"
echo "  CLI help  : tnl --help"
echo
$SUDO systemctl status tnl --no-pager || true
