# tnl

A lightweight, single-binary Cloudflare Tunnel controller and web dashboard built in Go. `tnl` acts as your local control plane—managing Cloudflare API v4 Ingress rules, proxied `CNAME` DNS records, expiring TTL tunnels, target health checks, and the background `cloudflared` connector process automatically.

## Quick Install (Arch Linux & Linux x86_64 / arm64)

```bash
curl -fsSL https://raw.githubusercontent.com/alyoxx/tnl/main/install.sh | bash
```

Once installed, open the dashboard at **`http://127.0.0.1:8787`** and paste a single `CF_API_TOKEN` (`Account · Cloudflare Tunnel · Edit` + `Zone · DNS · Edit`) into the Zero-Terminal Setup Wizard.

## Features

- **Single Binary (`//go:embed`)**: HTTP API, frosted-glass web UI, and CLI compiled into one static Go binary with zero runtime dependencies and `< 20 MB` RAM footprint.
- **Zero-Terminal Setup**: Verify `CF_API_TOKEN`, auto-discover Accounts/Zones/Tunnels, or create a Cloudflare-managed tunnel in one click.
- **Auto-Managed `cloudflared`**: Automatically downloads the official `cloudflared` binary for `amd64`/`arm64` into `~/.local/share/tnl/cloudflared` (no `sudo`/`pacman` needed), supervises it, and restarts on failure.
- **Command Island UI**: Liquid glass interface with OLED Dark Mode, smooth `.BASE_DOMAIN` expansion, TTL countdowns, offline QR codes, undo delete toast, and an emergency Kill Switch.
- **Full CLI**: Expose local ports with terminal QR codes, list routes, delete tunnels, or trigger the kill switch directly from your shell.

## CLI Reference

```bash
# Start server, web UI, and cloudflared supervisor
tnl serve [--listen 127.0.0.1:8787]

# Expose a local port or URL and print a scannable QR code
tnl 8089 tv
tnl http://10.3.3.3:8089 media --ttl 2h

# List active tunnels and local target health
tnl ls

# Remove a specific tunnel and its DNS CNAME record
tnl rm tv

# Emergency Kill Switch (clear all active Ingress rules, keep http_status:404)
tnl kill

# Self-update binary from GitHub Releases (with SHA256 verification)
tnl update
```

## Build From Source

```bash
git clone https://github.com/alyoxx/tnl.git
cd tnl
make build
./bin/tnl serve
```

## Service Management (`systemd`)

```bash
sudo systemctl status tnl
sudo systemctl restart tnl
journalctl -u tnl -f
```
