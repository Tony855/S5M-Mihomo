# S5M-Mihomo Docker 部署详细手册

> 适用仓库：[`Tony855/S5M-Mihomo`](https://github.com/Tony855/S5M-Mihomo)  
> 发布下载：[`GitHub Releases`](https://github.com/Tony855/S5M-Mihomo/releases)  
> 分发方式：GitHub Release 离线 Docker 镜像包；**不使用 GHCR，不执行 Registry 登录或推送**。  
> 支持架构：`linux/amd64`、`linux/arm64`。不支持 ARM32。  
> 持久化目录：`/data`。

## 1. 部署方式与组成

S5M-Mihomo 使用一个 Docker 镜像、一个容器运行管理程序和 Mihomo。S6 Overlay 为 PID 1，负责监督 Go 管理程序和 Mihomo。SQLite 数据库、当前生效配置和手动备份都保存在挂载到宿主机的 `/data`。

发布流程（手动触发 CI）：

1. 将准备发布的代码合并到 `main`，确保主分支 CI 通过。
2. 打开仓库 **Actions → Build s5m-mihomo image release → Run workflow**。
3. 在 `Use workflow from` 选择 `main`，在 `version` 输入版本号，例如 `v1.0.0`（必须使用 `vMAJOR.MINOR.PATCH` 格式，可带预发布后缀）。
4. 点击 **Run workflow**。CI 从所选分支当前提交构建 AMD64 和 ARM64 镜像。
5. 每个架构独立执行镜像架构检查和容器启动健康检查；任一架构失败都不会发布 Release。
6. 两个构建均成功后，CI 自动生成 SHA256 校验文件和版本清单，在所选源码提交上创建版本 Tag，创建 Draft Release、上传全部附件并校验文件清单，最后自动发布 Release。
7. 用户下载匹配架构的 TAR 包，通过 `docker load` 导入本机 Docker。

每个版本通过 Actions 表单输入，不需要维护者本地创建或推送 Git Tag。版本号必须唯一；已发布版本不会被覆盖，已有 Tag 若指向其他提交也会被拒绝。重复运行同一版本仅允许继续处理指向同一源码提交的 Draft Release。

Release 中的镜像只在构建 Runner 本地生成，再以文件附件形式上传。工作流不登录或推送镜像到 GHCR、Docker Hub 或其他 Registry；构建时仍会从上游获取 Dockerfile 指定的固定版本基础镜像。用户部署时无需访问镜像仓库。

## 2. 端口与安全边界

| 功能 | 容器端口 | 默认宿主机映射 | 说明 |
|---|---:|---:|---|
| 管理 UI/API | TCP 8081 | `127.0.0.1:8080` | 后台管理 |
| Mixed Proxy | TCP 7890 | `127.0.0.1:7890` | HTTP(S)/SOCKS 混合代理 |
| DNS | TCP/UDP 5353 | `127.0.0.1:5353` | DNS 监听，不是 53 |
| Mihomo Controller | TCP 9090 | 不映射 | 容器内部回环接口，禁止公网暴露 |

默认只绑定宿主机回环地址，其他设备不能直接连接这些服务。需要 LAN 访问时，应绑定具体可信网卡地址，并使用防火墙限制来源。不要为了方便直接把管理端口、代理端口或 DNS 端口全部开放到公网。

## 3. 部署前准备

### 3.1 支持环境

- Linux x86_64 或 ARM64 主机。
- Docker Engine，建议使用当前受支持版本。
- Docker Compose V2（命令为 `docker compose`）。
- 至少 1 GB 可用内存作为起步条件；实际容量取决于节点数量、规则和并发流量。
- 能访问 GitHub Releases 的网络，或通过其他设备下载后传输离线包。
- 足够的持久化磁盘空间。

检查：

```sh
docker version
docker compose version
docker info
uname -m
```

架构对应关系：

| `uname -m` | Release 文件 |
|---|---|
| `x86_64` | `linux-amd64.tar` |
| `aarch64` / `arm64` | `linux-arm64.tar` |

ARM32（例如 `armv7l`）不受支持。不要下载错误架构的镜像包。

### 3.2 创建目录

```sh
sudo mkdir -p /opt/s5m-mihomo/data
sudo chown -R "$USER":"$USER" /opt/s5m-mihomo
cd /opt/s5m-mihomo
```

目录最终如下：

```text
/opt/s5m-mihomo/
├── .env
├── docker-compose.yml
└── data/                 # SQLite、活动配置、备份
```

## 4. 下载 Release 镜像包

打开：

[`https://github.com/Tony855/S5M-Mihomo/releases`](https://github.com/Tony855/S5M-Mihomo/releases)

选择正式版本，不要下载 Draft 或 Pre-release，除非明确要测试预发布版本。

下载与主机 CPU 架构一致的 TAR 文件，同时下载同一 Release 中的 `SHA256SUMS` 和 `release-manifest.json`。例如：

```sh
VERSION=v1.0.0
ARCH=amd64  # ARM64 主机改为 arm64

curl -fL -o "s5m-mihomo-${VERSION}-linux-${ARCH}.tar" \
  "https://github.com/Tony855/S5M-Mihomo/releases/download/${VERSION}/s5m-mihomo-${VERSION}-linux-${ARCH}.tar"
curl -fL -o SHA256SUMS \
  "https://github.com/Tony855/S5M-Mihomo/releases/download/${VERSION}/SHA256SUMS"
curl -fL -o release-manifest.json \
  "https://github.com/Tony855/S5M-Mihomo/releases/download/${VERSION}/release-manifest.json"
```

如果服务器不能直接访问 GitHub，可在电脑浏览器下载上述附件，再通过 SCP、SFTP 或 U 盘传到 `/opt/s5m-mihomo`。

### 4.1 校验下载文件

必须在 TAR 文件与 `SHA256SUMS` 位于同一目录时执行：

```sh
grep "s5m-mihomo-${VERSION}-linux-${ARCH}.tar" SHA256SUMS | sha256sum -c -
```

必须显示所下载架构文件的 `OK`。如果显示 `FAILED`、找不到文件或校验文件来自其他版本，停止安装并重新下载。不要跳过校验。

### 4.2 导入镜像

```sh
docker load --input "s5m-mihomo-${VERSION}-linux-${ARCH}.tar"
docker image inspect "s5m-mihomo:${VERSION}" \
  --format 'OS={{.Os}} ARCH={{.Architecture}} TAG={{.RepoTags}}'
```

预期架构为 `linux/amd64` 或 `linux/arm64`，必须与主机一致。

> `docker load` 只导入镜像，不会启动容器，也不会修改现有数据。

## 5. 配置 Docker Compose

从同一版本 Tag 下载仓库根目录的 `docker-compose.yml`：

```sh
curl -fL -o docker-compose.yml \
  "https://raw.githubusercontent.com/Tony855/S5M-Mihomo/${VERSION}/docker-compose.yml"
```

创建 `.env`：

```sh
umask 077
cat > .env <<EOF
S5M_IMAGE_TAG=${VERSION}
S5M_ADMIN_USER=admin
S5M_ADMIN_PASSWORD=替换为至少12位的唯一强密码
S5M_WEB_BIND=127.0.0.1
S5M_PROXY_BIND=127.0.0.1
S5M_DNS_BIND=127.0.0.1
S5M_TRUSTED_PROXIES=
EOF
chmod 600 .env
```

请立即将示例密码替换为唯一强密码，不要原样使用。不要把 `.env` 提交到 Git、发送到群聊或放进公开工单。

Compose 镜像引用使用本地标签 `s5m-mihomo:${S5M_IMAGE_TAG}`，不会从任何 Registry 拉取镜像。

检查 Compose 渲染结果：

```sh
docker compose config
```

若提示 `S5M_IMAGE_TAG` 未设置，检查当前目录的 `.env`。若提示镜像不存在，检查 `docker image ls`、版本标签与导入架构。

## 6. 首次启动

```sh
docker image ls s5m-mihomo
docker compose up -d --pull never
docker compose ps
docker compose logs --tail=100 s5m-mihomo
```

`--pull never` 明确禁止 Compose 尝试从远程仓库拉取镜像。首次启动会初始化数据目录和管理员账户。

查看健康接口：

```sh
curl -fsS http://127.0.0.1:8080/api/v1/health
```

浏览器打开：

```text
http://127.0.0.1:8080
```

默认管理员用户名为 `admin`（除非设置了 `S5M_ADMIN_USER`），密码为首次启动时 `.env` 中的 `S5M_ADMIN_PASSWORD`。

首次登录后，确认后台、系统设置和运行状态页面正常。不要通过删除 `data/` 目录来解决登录问题，这会删除数据库、密钥、代理数据和配置。

## 7. 网络访问配置

### 7.1 仅本机访问（默认，推荐）

默认端口绑定为 `127.0.0.1`。在服务器本机使用 `http://127.0.0.1:8080`。远程管理建议通过 SSH 隧道：

```sh
ssh -L 8080:127.0.0.1:8080 user@YOUR_SERVER
```

然后在本地浏览器访问 `http://127.0.0.1:8080`。

### 7.2 允许指定 LAN 地址访问

编辑 `.env`，把管理界面绑定到宿主机实际 LAN IP，例如：

```dotenv
S5M_WEB_BIND=192.168.10.20
S5M_PROXY_BIND=192.168.10.20
S5M_DNS_BIND=192.168.10.20
```

重新应用：

```sh
docker compose up -d --pull never
```

仅当确实需要局域网客户端使用代理/DNS 时才开放对应端口。宿主机防火墙应限制来源网段。不要把示例 IP 原样照搬到你的服务器。

### 7.3 反向代理

如通过 Nginx、Caddy 等反向代理访问管理界面：

- 只代理管理 UI/API 的 TCP 8081（宿主机默认映射 8080）。
- TLS 在反向代理终止。
- 反向代理应覆盖或安全追加 `X-Forwarded-For`。
- 仅将反向代理的确切 IP 或可信 CIDR 写入 `S5M_TRUSTED_PROXIES`。
- 不要把公网用户网段、整个互联网或不可信容器网段加入可信代理列表。
- 不要代理或公开 Mihomo Controller 9090。

配置可信代理地址后重新启动容器：

```sh
docker compose up -d --pull never
```

## 8. 管理代理节点与配置

1. 登录后台。
2. 打开节点/代理管理页面。
3. 按实际协议填写服务器地址、端口、认证信息等字段。
4. 保存后确认节点出现在节点列表。
5. 使用后台提供的配置校验与发布操作。
6. 查看发布结果、Mihomo 状态和运行日志。
7. 先用单台测试客户端验证，不要一开始就修改全 LAN 的默认路由或 DNS。

配置发布会先校验候选配置，再切换为活动配置。默认未匹配流量采用拒绝策略（`MATCH,REJECT`），不要未经评估改成 DIRECT 兜底。项目仅保留当前生效配置，不提供用户可选择的 YAML 历史或回滚功能。

## 9. DNS 使用与验证

容器 DNS 端口是 TCP/UDP 5353，不是 53。默认宿主机监听 `127.0.0.1:5353`。

安装 DNS 测试工具后执行：

```sh
dig @127.0.0.1 -p 5353 example.com
dig +tcp @127.0.0.1 -p 5353 example.com
```

DNS 查询成功不等于已经证明 DNS 通过指定加密上游或代理出口。还需检查活动配置与运行日志。不要将 DNS 监听直接暴露给公网。若在路由器上做 DNS 重定向，必须分别处理 UDP/TCP，并单独评估 IPv6、DoT、DoQ 和 DoH。

## 10. 可选 Linux TUN

TUN 默认关闭。只有 Linux Docker 主机在确实需要透明代理时才启用；不要在 RouterOS 使用此 Compose 覆盖文件。

先检查宿主机：

```sh
test -c /dev/net/tun
```

使用双 Compose 文件：

```sh
docker compose -f docker-compose.yml -f docker-compose.tun.yml config
docker compose -f docker-compose.yml -f docker-compose.tun.yml up -d --pull never
```

覆盖文件增加 `NET_ADMIN`、传入 `/dev/net/tun` 并设置 `S5M_TUN_CAPABILITY=enabled`，不使用 privileged 模式。然后在 S5M 后台启用 TUN 并发布配置。

验证：

```sh
docker compose -f docker-compose.yml -f docker-compose.tun.yml ps
docker exec s5m-mihomo test -c /dev/net/tun
docker exec s5m-mihomo ip -d link
docker exec s5m-mihomo ip route
docker exec s5m-mihomo ip rule
```

路由改动可能中断远程连接。请在维护窗口或备用管理通道下操作。Compose 配置通过不代表真实内核路由已经通过验证。

## 11. 日常维护

查看状态和日志：

```sh
docker compose ps
docker compose logs --tail=200 s5m-mihomo
docker stats s5m-mihomo
docker inspect s5m-mihomo
```

重启：

```sh
docker compose restart s5m-mihomo
```

停止但保留数据：

```sh
docker compose down
```

不要使用 `docker compose down -v` 清除持久化数据卷，也不要删除 `data/` 目录。

## 12. 升级到新版本

升级前先确定目标 Release 版本与本机架构，下载新版本对应 TAR、`SHA256SUMS` 和同一 Tag 的 Compose 文件。只校验本机架构对应的那一行，避免因为没有下载另一架构的 TAR 而产生缺文件错误。

```sh
NEW_VERSION=v1.0.1
ARCH=amd64  # ARM64 主机改为 arm64

curl -fL -o "s5m-mihomo-${NEW_VERSION}-linux-${ARCH}.tar" \
  "https://github.com/Tony855/S5M-Mihomo/releases/download/${NEW_VERSION}/s5m-mihomo-${NEW_VERSION}-linux-${ARCH}.tar"
curl -fL -o SHA256SUMS \
  "https://github.com/Tony855/S5M-Mihomo/releases/download/${NEW_VERSION}/SHA256SUMS"
curl -fL -o docker-compose.yml \
  "https://raw.githubusercontent.com/Tony855/S5M-Mihomo/${NEW_VERSION}/docker-compose.yml"
grep "s5m-mihomo-${NEW_VERSION}-linux-${ARCH}.tar" SHA256SUMS | sha256sum -c -

# 先停止服务，确保 SQLite 文件处于一致状态
docker compose down

# 备份数据目录（在部署目录执行）
tar --xattrs --numeric-owner -czf "s5m-data-backup-$(date +%Y%m%d-%H%M%S).tar.gz" data

# 导入新镜像并更新 .env 版本
docker load --input "s5m-mihomo-${NEW_VERSION}-linux-${ARCH}.tar"
sed -i "s/^S5M_IMAGE_TAG=.*/S5M_IMAGE_TAG=${NEW_VERSION}/" .env

docker compose config
docker compose up -d --pull never
docker compose ps
docker compose logs --tail=100 s5m-mihomo
curl -fsS http://127.0.0.1:8080/api/v1/health
```

确认后台、节点、DNS 和代理流量正常后，再清理旧镜像。不要在验证前删除备份或旧镜像。不要在运行中的 SQLite 数据目录上直接复制文件作为唯一备份。

## 13. 备份与恢复

停机一致性备份：

```sh
docker compose down
tar --xattrs --numeric-owner -czf "s5m-data-backup.tar.gz" data
docker compose up -d --pull never
```

恢复前先停止容器，并保留当前数据目录副本：

```sh
docker compose down
mv data "data.before-restore.$(date +%Y%m%d-%H%M%S)"
mkdir data
tar --xattrs --numeric-owner -xzf s5m-data-backup.tar.gz -C .
docker compose up -d --pull never
```

恢复后检查 UID/GID 10001 的目录访问权限和服务健康状态。备份中包含数据库、密钥、代理凭据和配置，应加密存储并限制访问。

## 14. 卸载

先停止并删除容器：

```sh
docker compose down
```

如需保留数据，不要删除部署目录。确认不再需要数据且已有独立备份后，才可手动删除 `/opt/s5m-mihomo/data`。删除数据是不可逆操作。

## 15. 故障排查

| 现象 | 检查与处理 |
|---|---|
| `no matching manifest` / 架构不匹配 | 检查 `uname -m`、下载的 TAR 架构、`docker image inspect` |
| `No such image` | 检查 `S5M_IMAGE_TAG` 与导入镜像标签完全一致 |
| Compose 尝试拉取镜像 | 使用 `docker compose up -d --pull never`；检查 Compose 中是否引用远程 Registry |
| 容器不断重启 | 查看 `docker compose logs --tail=200`，检查初始密码、挂载目录和磁盘空间 |
| 后台无法访问 | 检查 `docker compose ps`、端口占用、绑定 IP 和防火墙 |
| DNS 无响应 | 确认 TCP/UDP 5353 已映射、监听和防火墙规则 |
| 数据目录权限错误 | 检查文件系统是否支持 POSIX owner/mode，确保应用 UID/GID 10001 可访问 |
| TUN 无法启动 | 检查 Linux TUN 设备、覆盖文件、NET_ADMIN 和后台 TUN 开关 |

常用检查：

```sh
docker compose config
docker compose ps
docker compose logs --tail=200 s5m-mihomo
docker image inspect "s5m-mihomo:${S5M_IMAGE_TAG}"
df -h
```

## 16. 安全检查清单

- [ ] 下载包来自目标版本的官方 GitHub Release。
- [ ] SHA256 校验通过。
- [ ] 镜像架构与主机架构一致。
- [ ] 使用唯一强管理员密码，`.env` 权限为 0600。
- [ ] Compose 使用本地镜像标签，启动时指定 `--pull never`。
- [ ] 管理端口默认仅绑定回环或受信任 LAN 地址。
- [ ] 不公开代理/DNS 端口，不映射 Controller 9090。
- [ ] 持久化 `data/` 已备份。
- [ ] TUN 仅在 Linux 上按需启用。
- [ ] 远程访问通过 VPN 或受信任反向代理。
- [ ] 不将密钥、密码和数据备份提交到 Git。

---

## English quick reference

1. Download the matching `linux-amd64` or `linux-arm64` TAR, `SHA256SUMS`, and `release-manifest.json` from the same GitHub Release.
2. Verify the matching architecture asset with `grep "s5m-mihomo-${VERSION}-linux-${ARCH}.tar" SHA256SUMS | sha256sum -c -`.
3. Import with `docker load --input <archive.tar>`.
4. Download the matching release's `docker-compose.yml`.
5. Set `S5M_IMAGE_TAG`, `S5M_ADMIN_PASSWORD`, and optional bind addresses in a mode-0600 `.env` file.
6. Run `docker compose config`, then `docker compose up -d --pull never`.
7. Check `docker compose ps`, logs, and `http://127.0.0.1:8080/api/v1/health`.
8. Persist and back up `./data`. Never delete it to troubleshoot a login issue.
9. Optional TUN is Linux-only and uses `docker-compose.tun.yml`; RouterOS uses VETH, not this TUN profile.
10. The release workflow performs no registry login or image push; the build still fetches the pinned base images from upstream registries.
