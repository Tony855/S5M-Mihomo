# S5M-Mihomo 安装、部署与配置手册
# S5M-Mihomo Installation, Deployment & Configuration Guide

> 适用项目 / Project: `Tony855/S5M-Mihomo`  
> 镜像 / Image: 从 GitHub Releases 下载对应架构的 Docker TAR 并本地导入 / Download the architecture-matched Docker TAR from GitHub Releases and load it locally  
> 支持架构 / Architectures: `linux/amd64`, `linux/arm64`  
> 数据目录 / Persistent data: `/data`  
 > Docker 离线下载、SHA256 校验、镜像导入及 Compose 部署的完整步骤见 [DOCKER_DEPLOYMENT_ZH.md](DOCKER_DEPLOYMENT_ZH.md)。本项目只通过 GitHub Releases 分发镜像，不使用 GHCR。  
> For the full offline download, SHA256 verification, image import and Compose deployment procedure, see [DOCKER_DEPLOYMENT_ZH.md](DOCKER_DEPLOYMENT_ZH.md). Images are distributed through GitHub Releases only; GHCR is not used.
> 本文以对应版本 Tag 的 Compose 与 RouterOS 示例为准。执行前请核对目标版本。  
> This guide follows the Compose and RouterOS examples from the matching release tag.

---

## 目录 / Contents

1. [产品结构与端口 / Architecture & ports](#1-产品结构与端口--architecture--ports)
2. [部署前准备 / Prerequisites](#2-部署前准备--prerequisites)
3. [Linux Docker 默认部署 / Linux Docker deployment](#3-linux-docker-默认部署--linux-docker-default-deployment)
4. [首次登录与基础设置 / First login & basic setup](#4-首次登录与基础设置--first-login--basic-setup)
5. [代理节点与配置发布 / Proxy nodes & configuration publishing](#5-代理节点与配置发布--proxy-nodes--configuration-publishing)
6. [DNS 配置 / DNS configuration](#6-dns-配置--dns-configuration)
7. [可选 Linux TUN / Optional Linux TUN](#7-可选-linux-tun--optional-linux-tun)
8. [RouterOS VETH 部署 / RouterOS VETH deployment](#8-routeros-veth-部署--routeros-veth-deployment)
9. [反向代理与远程访问 / Reverse proxy & remote access](#9-反向代理与远程访问--reverse-proxy--remote-access)
10. [升级、备份与恢复 / Upgrade, backup & restore](#10-升级备份与恢复--upgrade-backup--restore)
11. [验证清单 / Verification checklist](#11-验证清单--verification-checklist)
12. [故障排查 / Troubleshooting](#12-故障排查--troubleshooting)
13. [安全注意事项 / Security notes](#13-安全注意事项--security-notes)

---

## 1. 产品结构与端口 / Architecture & ports

S5M-Mihomo is a single-image, single-container deployment. S6 Overlay is PID 1 and supervises two long-running processes: the Go management application (`s5m`) and Mihomo. SQLite, the active Mihomo configuration and manual backups are persisted below `/data`. There is no separate Go Agent container, remote registration service, heartbeat service or command queue.

S5M-Mihomo 使用单镜像、单容器部署。S6 Overlay 作为 PID 1，负责监督 Go 管理程序（`s5m`）与 Mihomo 两个长期运行进程。SQLite、当前生效的 Mihomo 配置和手动备份保存在 `/data`。系统不需要独立 Go Agent 容器，也没有远程注册、心跳或命令队列服务。

| Service / 服务 | Container port / 容器端口 | Default host publish / 默认宿主机映射 | Purpose / 用途 |
|---|---:|---:|---|
| Management UI/API / 管理界面与 API | TCP 8081 | TCP 8080 on 127.0.0.1 | Login, settings, proxy and config management / 登录、设置、代理与配置管理 |
| Mihomo mixed proxy / 混合代理 | TCP 7890 | TCP 7890 on 127.0.0.1 | HTTP(S)/SOCKS mixed inbound / HTTP(S) 与 SOCKS 混合入口 |
| DNS | TCP+UDP 5353 | TCP+UDP 5353 on 127.0.0.1 | DNS listener / DNS 监听 |
| Mihomo controller / Mihomo 控制接口 | TCP 9090 | Not published; loopback only / 不映射，仅回环 | Internal application control / 应用内部控制 |

**Important / 重要：** Host port 8080 maps to container port 8081. Do not expose controller port 9090. Proxy and DNS ports bind to loopback by default and are not intended to be public Internet services.

宿主机 8080 映射到容器 8081。不要映射控制接口 9090。代理与 DNS 默认只绑定宿主机回环地址，不应作为公网服务开放。

### Network profiles / 网络模式

- **Default Docker profile / 默认 Docker 模式:** no TUN device, no `NET_ADMIN`, no privileged mode. Use the management UI and explicit proxy/DNS ports.
- **Linux TUN profile / Linux TUN 模式:** opt-in only; adds `NET_ADMIN` and `/dev/net/tun`. Use only on a Linux Docker host when transparent routing is required.
- **RouterOS profile / RouterOS 模式:** VETH networking; RouterOS owns routes, firewall and NAT. Keep Mihomo TUN disabled.

---

## 2. 部署前准备 / Prerequisites

### Linux Docker host / Linux Docker 主机

- A supported `linux/amd64` or `linux/arm64` host. / 支持的 amd64 或 arm64 Linux 主机。
- Docker Engine and Docker Compose plugin. / 已安装 Docker Engine 与 Docker Compose 插件。
- Persistent writable disk space for image layers and `./data`. / 为镜像层及 `./data` 准备可写持久存储。
- A unique administrator password with at least 12 characters. / 唯一管理员密码，至少 12 个字符。
- If LAN access is needed, a fixed trusted host address and firewall rules. / 如需局域网访问，准备固定可信主机地址及防火墙规则。

Check versions / 检查版本:

```sh
docker version
docker compose version
uname -m
```

Supported CPU mappings / CPU 架构对应关系:

| Host architecture / 主机架构 | Image platform / 镜像平台 |
|---|---|
| x86_64 / AMD64 | `linux/amd64` |
| aarch64 / ARM64 | `linux/arm64` |
| ARM32 / armv5 / armv7 | Not published by this project / 本项目未发布 |

### RouterOS / RouterOS 路由器

Use RouterOS 7.21 or later for the named environment and mount-list syntax shown below, on a device whose container runtime supports the image architecture: x86_64 or ARM64. ARM32-only devices are not supported by the published images. Install the matching Container package and prepare writable external storage. Container mode is disabled by default. Enable it with `/system/device-mode/update container=yes`; within the confirmation window, physically confirm the change using the device button or power-cycle procedure required by the installed RouterOS version. A normal software reboot alone may cancel the pending change. Do not proceed until container mode is confirmed enabled.

下文的命名环境变量列表与挂载列表语法要求 RouterOS 7.21 或更新版本。设备还必须支持 x86_64 或 ARM64 镜像；仅支持 ARM32 的设备不受支持。安装匹配的 Container 软件包并准备可写外置存储。Container 模式默认关闭，使用 `/system/device-mode/update container=yes` 启用；随后必须在规定时间内按设备要求通过实体按键或断电重启确认。单纯软件重启可能取消待确认变更。确认 Container 模式已启用后再继续。
---

## 3. Linux Docker 默认部署 / Linux Docker default deployment

### 3.1 Prepare a deployment directory / 创建部署目录

```sh
sudo mkdir -p /opt/s5m-mihomo
sudo chown "$USER":"$USER" /opt/s5m-mihomo
cd /opt/s5m-mihomo
```

Download or copy the `docker-compose.yml` from the same release tag into this directory. Download the matching architecture TAR and `SHA256SUMS` from that GitHub Release, verify the selected file, and import it with `docker load`. Do not replace it with an unrelated Compose example. The deployment directory should contain:

下载或复制仓库中的 `docker-compose.yml` 到该目录。不要用其他项目的 Compose 文件替代。目录结构示例：

```text
/opt/s5m-mihomo/
├── docker-compose.yml
└── data/                 # created on first start; persistent
```

Before creating the environment variables, import the versioned image archive and set the same version in `.env`. The full commands are in [the offline Docker manual](DOCKER_DEPLOYMENT_ZH.md). The Compose file requires a local image tag and will not pull from a registry. / 设置环境变量前，先导入版本化镜像包，并在 `.env` 中设置相同版本。完整命令见[Docker 离线部署手册](DOCKER_DEPLOYMENT_ZH.md)。Compose 要求本地镜像标签，不会从镜像仓库拉取。

### 3.2 Set the initial password / 设置初始管理员密码

Generate a strong unique password and export it in the current shell:

生成强度足够且唯一的密码，并在当前 Shell 中导出：

```sh
export S5M_IMAGE_TAG='vX.Y.Z'
export S5M_ADMIN_PASSWORD='REPLACE_WITH_A_UNIQUE_PASSWORD_12+'
```

The Compose file requires `S5M_ADMIN_PASSWORD`; it has no built-in default password. Use at least 12 characters. Avoid putting the real password into shell history, screenshots, tickets or shared logs. For unattended startup after reboot, use a protected environment file or secret-management mechanism supported by your host; restrict its permissions and do not commit it to Git.

Compose 文件强制要求提供 `S5M_ADMIN_PASSWORD`，没有内置默认密码。密码至少 12 个字符。不要把真实密码写入 Shell 历史、截图、工单或共享日志。若需重启后无人值守启动，请使用宿主机支持的受保护环境文件或密钥管理方式，限制文件权限，且不要提交到 Git。

### 3.3 Validate and start / 检查并启动

```sh
docker compose config
docker compose up -d --pull never
docker compose ps
docker compose logs --tail=100 s5m-mihomo
```

Expected result: the service is running. On first start, initialization creates or initializes application data and the administrator account in the persistent data directory. Do not delete `./data` to troubleshoot a login problem; doing so can destroy the database and configuration.

预期结果：服务处于运行状态。首次启动时，初始化流程会在持久化目录中创建或初始化应用数据及管理员账户。不要为了排查登录问题直接删除 `./data`，否则可能丢失数据库和配置。

### 3.4 Open the management UI / 打开管理后台

On the Docker host, open:

在 Docker 宿主机上访问：

```text
http://127.0.0.1:8080
```

For remote administration, first establish a secure path (VPN or a properly configured reverse proxy). Do not expose the unauthenticated proxy/DNS services or controller port to the public Internet.

远程管理请先建立安全访问通道（VPN 或正确配置的反向代理）。不要把未受保护的代理/DNS 服务或控制接口暴露到公网。

### 3.5 LAN binding (optional) / 可选局域网监听

The Compose file supports these variables:

Compose 文件支持以下变量：

| Variable / 变量 | Default / 默认值 | Function / 作用 |
|---|---|---|
| `S5M_WEB_BIND` | `127.0.0.1` | Host address for UI / 管理界面宿主机绑定地址 |
| `S5M_PROXY_BIND` | `127.0.0.1` | Host address for proxy / 代理宿主机绑定地址 |
| `S5M_DNS_BIND` | `127.0.0.1` | Host address for DNS / DNS 宿主机绑定地址 |

For example, to bind the UI to one trusted LAN interface only:

例如，只把管理界面绑定到一个可信 LAN 地址：

```sh
export S5M_WEB_BIND='192.168.10.20'
docker compose up -d --pull never
```

Do not use `0.0.0.0` unless the host firewall strictly limits access. Bind proxy/DNS separately and only when required. Never publish port 9090.

除非宿主机防火墙严格限制访问，否则不要使用 `0.0.0.0`。代理与 DNS 应单独按需绑定。绝不要映射 9090 端口。

---

## 4. 首次登录与基础设置 / First login & basic setup

1. Open the UI at `http://127.0.0.1:8080` (or your configured trusted address). / 使用本机地址或已配置的可信地址打开管理后台。
2. Sign in with the administrator username (default `admin`, unless overridden by `S5M_ADMIN_USER`) and the first-start password supplied through `S5M_ADMIN_PASSWORD`. / 使用管理员用户名（默认 `admin`，除非设置了 `S5M_ADMIN_USER`）和首次启动时提供的密码登录。
3. Confirm the application is responsive and that the system settings page loads. / 确认后台可正常操作，系统设置页面可以加载。
4. Review the proxy bind and DNS bind addresses before connecting other devices. / 接入其他设备前，先检查代理与 DNS 的监听地址。
5. Add only proxy nodes and credentials you are authorized to use. / 只添加你有权使用的代理节点及凭据。

The JWT and Mihomo API secrets are generated and persisted by the application. Do not manually invent, reuse, or publish these secrets. The Mihomo controller remains bound to loopback inside the container.

JWT 与 Mihomo API 密钥由应用生成并持久化。不要手工编造、重复使用或公开这些密钥。Mihomo 控制接口在容器内部保持回环监听。

---

## 5. 代理节点与配置发布 / Proxy nodes & configuration publishing

The management application is the source of truth for supported proxy entries and runtime settings. Exact form labels can vary by release; use the controls shown by the installed version rather than copying a configuration from another product.

管理程序负责维护受支持的代理节点和运行设置。不同版本的表单文字可能变化，请以当前安装版本页面显示的控件为准，不要照搬其他产品的配置。

Recommended workflow / 推荐流程:

1. Open proxy/node management. / 打开代理或节点管理页面。
2. Add a node using its supported protocol and required connection fields. / 按节点协议填写必要连接信息。
3. Save the node and confirm it appears in the node list. / 保存节点，并确认节点出现在列表中。
4. Add any required source CIDR or access restrictions only when you understand the network scope. / 仅在明确网络范围时配置来源 CIDR 或访问限制。
5. Generate/publish the active configuration using the application's validation-and-publish action. / 使用应用提供的配置校验与发布操作生成并发布当前配置。
6. Confirm the publish result and check the runtime status/logs. / 确认发布结果，并检查运行状态及日志。

The configuration pipeline validates the candidate before activating it. The runtime default for unmatched traffic is fail-closed (`MATCH,REJECT`); do not change it to a direct fallback unless that is an explicit, reviewed policy decision. Only the active configuration is retained; this project does not provide user-selectable configuration history or rollback.

配置发布流程会先校验候选配置，再激活配置。未匹配流量默认拒绝（`MATCH,REJECT`），除非经过明确评估，不要将其改成 DIRECT 兜底。本项目只保留当前生效配置，不提供用户可选的配置历史或回滚功能。

### Safe first test / 首次安全测试

Start with one test client and a non-production node. Verify the expected proxy protocol and outbound reachability before changing LAN-wide routing or DNS. Keep an alternate management path available.

先用一台测试客户端和非生产节点验证。确认代理协议及出站连通性正常后，再考虑修改全 LAN 路由或 DNS。保留备用管理通道。

---

## 6. DNS 配置 / DNS configuration

The container DNS listener is port `5353` on both UDP and TCP. It is not port 53. The default Compose mapping publishes host port 5353 to container port 5353 on loopback.

容器 DNS 监听端口为 UDP/TCP `5353`，不是 53。默认 Compose 将宿主机回环地址的 5353 映射到容器 5353。

Local host checks / 本机检查:

```sh
# UDP DNS query / UDP DNS 查询
dig @127.0.0.1 -p 5353 example.com

# TCP DNS query / TCP DNS 查询
dig +tcp @127.0.0.1 -p 5353 example.com
```

If `dig` is unavailable, install the DNS utilities package for your distribution. A successful DNS response alone does not prove that the query used the intended encrypted upstream or proxy egress; verify the active Mihomo DNS configuration and runtime logs as well.

若系统没有 `dig`，请安装对应发行版的 DNS 工具包。DNS 返回成功本身不能证明查询使用了预期的加密上游或代理出口，还需检查当前 Mihomo DNS 配置与运行日志。

### DNS safety / DNS 安全原则

- Do not assume port 53 is listening in the container. / 不要假设容器监听 53 端口。
- Do not expose DNS to the public Internet. / 不要将 DNS 服务暴露到公网。
- When configuring RouterOS DNS redirection, handle both UDP and TCP and review IPv6 separately. / RouterOS DNS 重定向必须同时处理 UDP/TCP，并单独评估 IPv6。
- Blocking ports 53 and 853 alone does not block DoH/DoQ carried over other ports, commonly 443. / 仅封锁 53 和 853 不能阻止经其他端口（常见为 443）传输的 DoH/DoQ。
- Do not describe a port-only filter as complete DNS leak prevention. / 不要把仅按端口过滤描述为完整 DNS 防泄漏方案。

---

## 7. 可选 Linux TUN / Optional Linux TUN

**This section is for Linux Docker hosts only. Do not use this profile on RouterOS.** TUN is disabled by default and the standard Compose file grants no network-administration capability.

**本节仅适用于 Linux Docker 主机，不适用于 RouterOS。** 默认关闭 TUN，标准 Compose 文件不会授予网络管理能力。

### 7.1 Host prerequisites / 宿主机要求

```sh
test -c /dev/net/tun
docker info >/dev/null
```

The host must expose the TUN character device. Do not proceed if the command fails.

宿主机必须提供 TUN 字符设备。如果检查失败，不要继续。

### 7.2 Start with the TUN override / 使用 TUN 覆盖配置启动

```sh
export S5M_ADMIN_PASSWORD='YOUR_UNIQUE_PASSWORD'
docker compose -f docker-compose.yml -f docker-compose.tun.yml config
docker compose -f docker-compose.yml -f docker-compose.tun.yml up -d
```

The override adds `NET_ADMIN`, passes `/dev/net/tun`, and sets `S5M_TUN_CAPABILITY=enabled`. It does not use privileged mode. Enable TUN in the S5M settings and publish a valid configuration only after the container is running.

覆盖配置会增加 `NET_ADMIN`、传入 `/dev/net/tun`，并设置 `S5M_TUN_CAPABILITY=enabled`，不会使用 privileged 模式。容器运行后，再在 S5M 设置中启用 TUN 并发布有效配置。

### 7.3 Validate / 验证

```sh
docker compose -f docker-compose.yml -f docker-compose.tun.yml ps
docker exec s5m-mihomo test -c /dev/net/tun
docker exec s5m-mihomo ip -d link
docker exec s5m-mihomo ip route
docker exec s5m-mihomo ip rule
```

Test only on a disposable host or maintenance window. Confirm the intended traffic path, DNS behavior, fail-closed behavior and host routes. A successful Compose render does not prove kernel routing or real traffic works. Do not test routing changes over your only remote management connection.

只在临时测试主机或维护窗口验证。确认流量路径、DNS 行为、故障关闭行为及宿主机路由。Compose 渲染成功不代表内核路由或真实流量已正常。不要通过唯一的远程管理连接测试路由变更。

---

## 8. RouterOS VETH 部署 / RouterOS VETH deployment

RouterOS uses VETH. RouterOS itself owns routing, firewall, NAT and policy routing. Keep Mihomo TUN disabled; do not apply `docker-compose.tun.yml` to RouterOS.

RouterOS 使用 VETH，由 RouterOS 自己管理路由、防火墙、NAT 和策略路由。保持 Mihomo TUN 关闭；不要在 RouterOS 上套用 `docker-compose.tun.yml`。

### 8.1 Plan addresses and storage / 规划地址与存储

The following values are examples only. Replace them to match your actual LAN and storage:

以下仅为示例，请按实际 LAN 与存储修改：

| Item / 项目 | Example / 示例 |
|---|---|
| RouterOS LAN/VETH gateway / RouterOS 网关 | `172.31.255.1/24` |
| Container VETH IP / 容器 VETH 地址 | `172.31.255.2/24` |
| RouterOS bridge / 网桥 | `containers` |
| Persistent data mount source / 持久化目录 | `disk1/s5m-mihomo/data` |
| Container root directory / 容器根目录 | `disk1/s5m-mihomo/root` |
| Web UI / 管理界面 | `http://ROUTER_LAN_IP:8080` after port forwarding, or the container address/port as permitted by firewall / 按防火墙策略通过映射地址访问 |

Before using an existing production data directory, test a scratch directory on the same storage. It must preserve POSIX owner UID/GID and mode bits, including `chown` to UID/GID 10001 and directory/file modes 0700/0600. If the storage does not preserve these semantics, stop and do not mount the production data.

在使用已有生产数据目录前，先在同一存储介质上测试临时目录。存储必须能持久保留 POSIX UID/GID 与权限位，包括 `chown` 到 UID/GID 10001，以及目录/文件权限 0700/0600。如果不支持，立即停止，不要挂载生产数据。

### 8.2 Create VETH and bridge / 创建 VETH 与网桥

Example RouterOS commands; adapt interface names and addresses:

RouterOS 命令示例，请按实际接口名称和地址调整：

```routeros
/interface/veth/add name=veth-s5m address=172.31.255.2/24 gateway=172.31.255.1
/interface/bridge/add name=containers
/ip/address/add address=172.31.255.1/24 interface=containers
/interface/bridge/port/add bridge=containers interface=veth-s5m
/ip/firewall/nat/add chain=srcnat action=masquerade src-address=172.31.255.0/24
```

If a suitable bridge already exists, reuse it rather than creating a duplicate. Ensure the subnet does not overlap with LAN, VPN or other container networks.

如果已有合适网桥，应复用而不是重复创建。确保该网段不与 LAN、VPN 或其他容器网络冲突。

### 8.3 Create environment and mount lists / 创建环境变量与挂载列表

Use a unique administrator password of at least 12 characters. RouterOS terminal history and exported configuration may contain environment values; protect those records.

使用至少 12 个字符的唯一管理员密码。RouterOS 终端历史和导出的配置可能包含环境变量值，请保护这些记录。

```routeros
/container/envs/add list=ENV_S5M key=S5M_ADMIN_USER value="admin"
/container/envs/add list=ENV_S5M key=S5M_ADMIN_PASSWORD value="REPLACE_WITH_UNIQUE_16+_CHAR_PASSWORD"
/container/envs/add list=ENV_S5M key=S5M_ADDR value=":8081"
/container/envs/add list=ENV_S5M key=S5M_DATA_DIR value="/data"
/container/envs/add list=ENV_S5M key=MIHOMO_API value="http://127.0.0.1:9090"

/container/mounts/add list=MOUNT_S5M src=disk1/s5m-mihomo/data dst=/data
/container/config/set tmpdir=disk1/tmp
```

Create the source directories on the selected disk first. The `/data` mount must be persistent and writable by the application after its initialization ownership migration.

先在所选磁盘上创建源目录。`/data` 必须是持久化挂载，并且在初始化所有权迁移后可由应用正常写入。

### 8.4 Create and start the container / 创建并启动容器

```routeros
/container/add file=disk1/s5m-mihomo/s5m-mihomo-arm64.tar interface=veth-s5m root-dir=disk1/s5m-mihomo/root mountlists=MOUNT_S5M envlists=ENV_S5M name=s5m-mihomo start-on-boot=yes logging=yes
# Wait for /container/print to show the image is fully downloaded/extracted and status=stopped.\n/container/print\n/container/start [find where name="s5m-mihomo"]
```

Wait for image download/extraction and startup. Inspect container status and logs in RouterOS before changing firewall rules.

等待镜像下载、解压及启动完成。修改防火墙规则前，先在 RouterOS 中检查容器状态与日志。

### 8.5 Access the Web UI / 访问管理界面

The application listens on container TCP 8081. If you want to use RouterOS LAN address port 8080, add a narrowly scoped destination-NAT rule. Example:

应用在容器 TCP 8081 端口监听。如需通过 RouterOS LAN 地址的 8080 端口访问，可添加范围受限的目标 NAT 规则。示例：

```routeros
/ip/firewall/nat/add chain=dstnat action=dst-nat dst-address=ROUTER_LAN_IP protocol=tcp dst-port=8080 to-addresses=172.31.255.2 to-ports=8081
```

The proxy service is TCP 7890 and DNS is TCP/UDP 5353 on the container address. Permit them only from intended client networks. Never forward controller port 9090.

容器代理服务为 TCP 7890，DNS 为 TCP/UDP 5353。只允许预期客户端网段访问。绝不要转发控制接口 9090。

### 8.6 DNS interception and firewall / DNS 劫持与防火墙

The project DNS listener is 5353, not 53. If RouterOS redirects client DNS, redirect both UDP and TCP port 53 to container port 5353. Review rule order and existing FastTrack, NAT, IPv6 and policy-routing rules before applying.

项目 DNS 监听端口为 5353，不是 53。如果 RouterOS 要重定向客户端 DNS，应同时将 UDP/TCP 53 转发到容器 5353。应用前检查规则顺序、现有 FastTrack、NAT、IPv6 与策略路由规则。

Example redirect (replace the LAN interface list and container IP):

重定向示例（替换 LAN 接口列表及容器 IP）：

```routeros
/ip firewall nat
add chain=dstnat in-interface-list=LAN protocol=udp dst-port=53 action=dst-nat to-addresses=172.31.255.2 to-ports=5353 comment="S5M DNS UDP"
add chain=dstnat in-interface-list=LAN protocol=tcp dst-port=53 action=dst-nat to-addresses=172.31.255.2 to-ports=5353 comment="S5M DNS TCP"
```

Do not paste generic firewall drops into a live router without reviewing the complete firewall policy. DNS bypass protection must account for IPv6 and encrypted DNS transports. Blocking 53/853 does not block DoH/DoQ over 443. Test with one client first and verify NAT/filter counters.

不要在未检查完整防火墙策略的情况下，将通用丢弃规则直接粘贴到生产路由器。DNS 防绕过必须考虑 IPv6 与加密 DNS 传输。封锁 53/853 不能封锁经 443 传输的 DoH/DoQ。先用一台客户端测试，并检查 NAT/Filter 计数器。

### 8.7 RouterOS offline image import / RouterOS 离线导入镜像

Download the matching architecture TAR from the GitHub Release. The image is distributed as an offline archive; no GHCR access or registry login is required:

从 GitHub Release 下载匹配架构的离线 TAR。镜像不依赖 GHCR，也不需要登录镜像仓库：

```sh
docker load --input s5m-mihomo-vX.Y.Z-linux-arm64.tar
# The Release archive contains the version-tagged local image s5m-mihomo:vX.Y.Z
```

For x86 RouterOS, use the `linux-amd64` Release asset. Upload the matching TAR to the router and create the container using its `file=` parameter instead of `remote-image=`. Ensure the platform matches the hardware.

x86 RouterOS 请下载 `linux-amd64` Release 附件。将对应 TAR 上传到路由器后，创建容器时使用 `file=` 参数。镜像平台必须与硬件一致。

---

## 9. 反向代理与远程访问 / Reverse proxy & remote access

By default, the login limiter trusts the TCP peer address and ignores forwarded-IP headers. If the UI is intentionally behind a reverse proxy, set `S5M_TRUSTED_PROXIES` to the exact proxy IP addresses or CIDR ranges, comma-separated.

默认登录限速器信任 TCP 对端地址，并忽略转发 IP 请求头。如果管理界面确实位于反向代理后面，请将 `S5M_TRUSTED_PROXIES` 设置为反向代理的精确 IP 或 CIDR 网段，多个值以逗号分隔。

Example / 示例:

```sh
export S5M_TRUSTED_PROXIES='127.0.0.1/32,10.20.0.0/16'
docker compose up -d --pull never
```

Only add networks controlled by your reverse proxy. The proxy must overwrite or safely append `X-Forwarded-For`. Never trust client-controlled networks. Invalid CIDRs cause startup failure; malformed forwarded chains fall back to the TCP peer.

只添加由你控制的反向代理网段。反向代理必须覆盖或安全追加 `X-Forwarded-For`。绝不要信任客户端可控网段。无效 CIDR 会导致应用启动失败；格式错误的转发链会回退到 TCP 对端地址。

Use HTTPS, restrict access to the UI, and keep proxy/DNS listeners private. Do not proxy or publish the Mihomo controller port 9090.

使用 HTTPS 并限制管理界面访问，代理/DNS 监听保持私有。不要代理或公开 Mihomo 控制接口 9090。

---

## 10. 升级、备份与恢复 / Upgrade, backup & restore

### 10.1 Back up before upgrading / 升级前备份

Stop and back up the persistent data directory or take a storage snapshot using your platform's supported method. For a simple Docker deployment:

停止服务并备份持久化数据目录，或使用平台支持的存储快照。简单 Docker 部署可执行：

```sh
cd /opt/s5m-mihomo
docker compose stop
tar --numeric-owner -czf "s5m-data-$(date +%Y%m%d-%H%M%S).tar.gz" data
docker compose start
```

Store the backup outside the application data directory and restrict access because it may contain account and proxy configuration secrets. Verify the archive can be listed:

备份应保存在应用数据目录之外，并限制访问，因为其中可能包含账户和代理配置密钥。检查压缩包可正常读取：

```sh
tar -tzf s5m-data-YYYYMMDD-HHMMSS.tar.gz | head
```

### 10.2 Upgrade image / 升级镜像

```sh
# Download and verify the matching Release asset first.
grep 's5m-mihomo-vX.Y.Z-linux-ARCH.tar' SHA256SUMS | sha256sum -c -
docker load --input s5m-mihomo-vX.Y.Z-linux-ARCH.tar
# Set S5M_IMAGE_TAG=vX.Y.Z in .env, then:
docker compose up -d --pull never
docker compose ps
docker compose logs --tail=150 s5m-mihomo
```

Keep `/data` mounted across container recreation. Never use `docker compose down -v` for routine upgrades; do not remove the data directory. Review release notes before upgrading because schema/data initialization may change.

重建容器时必须保留 `/data` 挂载。日常升级不要执行 `docker compose down -v`，也不要删除数据目录。升级前阅读发布说明，因为数据库结构或初始化逻辑可能变化。

### 10.3 Restore / 恢复

Restore only after stopping the service. Move the current data directory aside, extract the verified backup into the expected location, confirm ownership/permissions, then start the service. Prefer testing restore on a copy first.

恢复前先停止服务。将当前数据目录移至其他位置，把已验证备份解压到预期位置，检查所有权和权限后再启动。优先在副本上测试恢复。

```sh
cd /opt/s5m-mihomo
docker compose stop
mv data "data.before-restore-$(date +%Y%m%d-%H%M%S)"
mkdir data
tar --numeric-owner -xzf /secure/backup/s5m-data-backup.tar.gz -C .
docker compose up -d --pull never
docker compose logs --tail=150 s5m-mihomo
```

Adjust the archive path and extraction layout to match how the backup was created. Do not overwrite the only copy of the current data. Verify administrator login, proxy inventory, configuration publishing and DNS before returning the service to users.

请根据备份时的目录结构调整压缩包路径与解压布局。不要覆盖当前数据的唯一副本。恢复后先验证管理员登录、代理节点、配置发布与 DNS，再向用户开放服务。

---

## 11. 验证清单 / Verification checklist

### Docker default profile / Docker 默认模式

```sh
docker compose ps
docker compose config
docker inspect s5m-mihomo --format '{{json .HostConfig.PortBindings}}'
docker exec s5m-mihomo sh -c 'id; ls -ld /data'
```

Confirm / 确认:

- [ ] UI host port 8080 maps to container 8081. / 管理界面宿主机 8080 映射容器 8081。
- [ ] Proxy 7890 and DNS 5353 bind to loopback unless intentionally changed. / 代理 7890 与 DNS 5353 默认绑定回环地址。
- [ ] No published port 9090. / 未映射 9090。
- [ ] Default profile has no TUN device, `NET_ADMIN` or privileged mode. / 默认模式没有 TUN 设备、`NET_ADMIN` 或 privileged。
- [ ] Both application processes run as UID/GID 10001. / 两个应用进程以 UID/GID 10001 运行。
- [ ] Data survives container recreation. / 重建容器后数据仍存在。
- [ ] Login, proxy config validation and publish work. / 登录、代理配置校验与发布正常。

### RouterOS / RouterOS 验证

- [ ] Image architecture matches the router CPU. / 镜像架构与路由器 CPU 一致。
- [ ] VETH address, bridge and gateway are reachable. / VETH 地址、网桥与网关可达。
- [ ] `/data` storage preserves UID/GID and mode bits. / `/data` 存储能保留 UID/GID 与权限位。
- [ ] UI 8081, proxy 7890 and DNS 5353 are reachable only from intended networks. / 管理 8081、代理 7890、DNS 5353 仅允许预期网段访问。
- [ ] TUN remains disabled. / TUN 保持关闭。
- [ ] RouterOS NAT/filter/FastTrack/IPv6 behavior has been checked on the target device. / 已在目标设备检查 NAT/Filter/FastTrack/IPv6 行为。
- [ ] Restart/reboot preserves application data. / 容器重启及路由器重启后数据仍保留。

A CI pass is not physical-device acceptance. Mark any unperformed RouterOS or Linux host traffic test as **Not tested / 未测试**, not passed.

CI 通过不等于实机验收。未执行的 RouterOS 或 Linux 主机流量测试必须标记为**未测试**，不能标记为通过。

---

## 12. 故障排查 / Troubleshooting

| Symptom / 现象 | Checks / 检查项 | Action / 处理 |
|---|---|---|
| Container exits / 容器退出 | `docker compose ps`, `docker compose logs --tail=200` | Check required password, image architecture, storage permissions and startup errors. / 检查必需密码、镜像架构、存储权限及启动错误。 |
| Cannot open UI / 管理界面打不开 | Host bind, port 8080, firewall, container logs / 绑定地址、8080 端口、防火墙、容器日志 | Confirm host 8080 -> container 8081 and access from an allowed source. / 确认宿主机 8080 -> 容器 8081，并从允许来源访问。 |
| Login fails / 登录失败 | Correct username/password and persistent `/data` / 用户名密码及持久化 `/data` | Do not delete the database; inspect logs and confirm the intended volume is mounted. / 不要删除数据库；检查日志及挂载卷。 |
| Proxy unavailable / 代理不可用 | Port 7890 binding, node parameters, publish status, runtime logs / 7890 绑定、节点参数、发布状态、运行日志 | Test one known-good node and confirm the configuration was published. / 使用一个已知可用节点测试，并确认配置已发布。 |
| DNS timeout / DNS 超时 | UDP and TCP 5353, firewall, upstream and DNS runtime logs / UDP/TCP 5353、防火墙、上游与 DNS 日志 | Test UDP and TCP separately; do not assume port 53 is the container listener. / 分别测试 UDP/TCP；不要误认为容器监听 53。 |
| TUN cannot start / TUN 无法启动 | Linux host `/dev/net/tun`, override file, `NET_ADMIN`, TUN setting / Linux 主机设备、覆盖文件、权限、TUN 设置 | Use only on Linux Docker; do not enable on RouterOS. / 仅用于 Linux Docker；RouterOS 不启用。 |
| RouterOS data permission error / RouterOS 数据权限错误 | Storage filesystem owner/mode persistence / 存储文件系统所有权与权限持久性 | Stop and validate a scratch mount; do not recursively chmod/chown production data manually. / 停止服务并测试临时挂载；不要手工递归修改生产数据权限。 |
| Reverse proxy login limiter issue / 反向代理登录限速异常 | `S5M_TRUSTED_PROXIES`, actual TCP peer, forwarded chain / 可信代理列表、TCP 对端、转发链 | Trust only exact proxy IP/CIDR and ensure proxy sanitizes X-Forwarded-For. / 只信任精确代理 IP/CIDR，并确保代理安全处理 X-Forwarded-For。 |

Useful Docker diagnostics / 常用 Docker 诊断命令:

```sh
docker compose ps
docker compose logs --tail=200 s5m-mihomo
docker inspect s5m-mihomo
docker exec s5m-mihomo sh -c 'id; ps; ls -la /data'
```

Redact passwords, tokens, proxy credentials, private addresses and database contents before sharing logs or diagnostics.

分享日志或诊断结果前，必须脱敏密码、令牌、代理凭据、私有地址及数据库内容。

---

## 13. 安全注意事项 / Security notes

1. Use a unique first-start administrator password (12+ characters). / 使用唯一的首次管理员密码（至少 12 个字符）。
2. Keep management UI, proxy and DNS private; expose only what is necessary. / 管理界面、代理与 DNS 保持私有，只开放必要服务。
3. Never publish Mihomo controller port 9090. / 绝不公开 Mihomo 控制接口 9090。
4. Keep TUN disabled unless Linux transparent routing is explicitly required. / 除非明确需要 Linux 透明路由，否则保持 TUN 关闭。
5. RouterOS must use VETH and RouterOS-managed routing/firewall. / RouterOS 必须使用 VETH，并由 RouterOS 管理路由与防火墙。
6. Preserve the complete `/data` directory and back it up before upgrades. / 保留完整 `/data` 目录，并在升级前备份。
7. Do not expose secrets in environment dumps, terminal history, screenshots or issue reports. / 不要在环境变量转储、终端历史、截图或问题报告中泄露密钥。
8. Treat firewall snippets as examples, not a complete production policy. / 防火墙片段仅为示例，不是完整生产策略。
9. CI results do not replace target-host or router hardware validation. / CI 结果不能替代目标主机或路由器实机验证。

---

## References / 参考资料

- Project README / 项目说明: https://github.com/Tony855/S5M-Mihomo
- Docker Compose / 默认部署定义: https://github.com/Tony855/S5M-Mihomo/blob/main/docker-compose.yml
- Optional Linux TUN profile / Linux TUN 可选配置: https://github.com/Tony855/S5M-Mihomo/blob/main/docker-compose.tun.yml
- RouterOS container deployment / RouterOS 容器部署: https://github.com/Tony855/S5M-Mihomo/blob/main/docs/ROUTEROS_CONTAINER.md
- Field acceptance runbook / 实机验收手册: https://github.com/Tony855/S5M-Mihomo/blob/main/docs/FIELD_ACCEPTANCE.md
- MikroTik RouterOS Container manual / MikroTik RouterOS 容器官方手册: https://manual.mikrotik.com/docs/containers/

**Version note / 版本说明:** This guide describes the repository configuration inspected when it was written. Always compare the Compose files and release notes for the exact image tag you deploy. / 本手册基于编写时检查的仓库配置。实际部署时，请以所选镜像标签对应的 Compose 文件和发布说明为准。
