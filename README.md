# S5M-Mihomo

Single-image Mihomo management system: Go administrator control plane and Mihomo run in one container, supervised by S6 Overlay. No Go Agent, remote registration, heartbeat, command queue or Agent image.

## Supported platforms
- `linux/amd64` (RouterOS x86 and standard AMD64)
- `linux/arm64` (RouterOS ARM64 and standard ARM64)

Images are distributed as architecture-specific Docker TAR archives attached to [GitHub Releases](https://github.com/Tony855/S5M-Mihomo/releases). No registry image publishing or runtime image pull is required.

## One-container process model
- S6 Overlay `/init` is PID 1.
- S6 `cont-init.d` initializes SQLite secrets/admin and creates the first Mihomo YAML.
- `mihomo` and `s5m` are supervised long-running services; S6 restarts either process if it exits.
- SQLite, active config and backups persist under `/data`.

## Docker Compose
First download the matching `linux/amd64` or `linux/arm64` TAR from [GitHub Releases](https://github.com/Tony855/S5M-Mihomo/releases), verify its SHA256, and import it with `docker load`. Set `S5M_IMAGE_TAG` to the Release tag (for example `v1.0.0`) and a unique first-start password of at least 12 characters, then run:

```sh
export S5M_IMAGE_TAG=vX.Y.Z
export S5M_ADMIN_PASSWORD="replace-with-a-long-unique-password"
docker compose up -d --pull never
```

Management UI: `http://127.0.0.1:8080`; proxy mixed port `7890`; DNS `5353/tcp,udp`. Docker Compose binds all published ports to loopback by default so the unauthenticated proxy and DNS listener are not exposed publicly. For LAN access, set `S5M_WEB_BIND`, `S5M_PROXY_BIND`, and `S5M_DNS_BIND` to a specific trusted host address (or `0.0.0.0` only behind a restrictive firewall). TUN is disabled by default.

### Optional Linux Docker TUN profile

TUN stays disabled by default and the standard Compose file does not grant network-administration privileges. On a Linux Docker host with `/dev/net/tun` available, opt in explicitly:

```sh
docker compose -f docker-compose.yml -f docker-compose.tun.yml up -d
```

Then enable TUN in the S5M settings and publish the configuration. This override grants `NET_ADMIN` and passes `/dev/net/tun` into the container; use it only when you trust the configured proxy nodes and need TUN routing. It is not for RouterOS, which must continue using the VETH profile with TUN disabled.

## RouterOS
RouterOS uses VETH, root-dir, envlist and mountlists. The image avoids Docker-only healthchecks, tini, privileged mode and mandatory TUN/device/capability flags. See [docs/ROUTEROS_CONTAINER.md](docs/ROUTEROS_CONTAINER.md) and the [field acceptance runbook](docs/FIELD_ACCEPTANCE.md). RouterOS owns routing/firewall policy; keep Mihomo TUN disabled.

## Reverse-proxy deployments

The login failure limiter uses the TCP peer address by default and ignores forwarded-IP headers. If the admin UI is intentionally placed behind a reverse proxy, set `S5M_TRUSTED_PROXIES` to a comma-separated list of the proxy's exact IP addresses or CIDR ranges (for example, `127.0.0.1/32,10.20.0.0/16`). Only requests whose immediate peer matches this allowlist may use `X-Forwarded-For`; the application walks the chain from right to left and selects the first untrusted address. Invalid CIDRs fail startup, and malformed forwarded chains fall back to the TCP peer. Never add client-controlled networks to this allowlist. The proxy must overwrite or safely append `X-Forwarded-For`.

## Security
- No default administrator password; first boot requires `S5M_ADMIN_PASSWORD` >= 12 chars.
- JWT and Mihomo API secrets are generated once and persisted in SQLite.
- Mihomo controller binds to loopback only.
- Unmatched traffic defaults to `MATCH,REJECT` (fail closed).
- Core upgrades are delivered through a new multi-architecture image, not in-place binary mutation.
- Mihomo and S6 archives are SHA-256 checked during image build.

## Legacy DB migration
On first startup the app removes Agent authorization settings, Agent-only tables, the old proxy `machine_code` column, and obsolete configuration-history data. Admin accounts, proxy entries, source CIDRs and supported runtime settings are preserved. Only the current active configuration is retained; published YAML history is not preserved. Back up `/data` before upgrading.


## Installation and deployment manual / 安装部署手册

See the [detailed offline Docker deployment manual](docs/DOCKER_DEPLOYMENT_ZH.md) and the [Chinese-English installation, deployment and configuration guide](docs/INSTALL_DEPLOY_CONFIG_ZH_EN.md). Download architecture-matched image TAR files from [GitHub Releases](https://github.com/Tony855/S5M-Mihomo/releases); GHCR is not used.

[Docker 离线部署详细手册](docs/DOCKER_DEPLOYMENT_ZH.md)介绍 Release 下载、SHA256 校验、镜像导入、Compose 启动、网络、安全、升级和备份。镜像仅通过 GitHub Releases 分发，不使用 GHCR。
