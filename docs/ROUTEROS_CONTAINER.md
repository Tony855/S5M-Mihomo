# RouterOS Container deployment

This image runs as one RouterOS container connected through VETH. RouterOS supports ARM64 and x86 container images. Download the matching `linux/arm64` or `linux/amd64` offline TAR from the project's GitHub Release; EN7562CT devices such as hEX Refresh are ARM32v5-only and are not supported. No GHCR registry login is required.

## Runtime profile
- Keep Mihomo `tun.enable: false`. The image does not assume RouterOS passes `/dev/net/tun`, `CAP_NET_ADMIN`, or host route control.
- RouterOS owns VETH, routes, firewall, NAT and policy routing. Mihomo listens on mixed proxy port `7890` and DNS `5353`.
- Go and Mihomo are S6-supervised in the same image; no Agent container is required.
- Persist `/data` on external storage that preserves POSIX UID/GID ownership and mode bits. First start migrates data ownership to UID/GID 10001 and restricts directories/files to 0700/0600; verify the RouterOS storage filesystem supports `chown`/`chmod` before upgrading. MikroTik recommends fast external storage for container layers and volumes.
- Install the RouterOS `container` package and enable container mode. Enabling container mode requires physical confirmation on the router.

## Example RouterOS configuration
Replace interface, address and password values for your LAN.

```routeros
/interface/veth/add name=veth-s5m address=172.31.255.2/24 gateway=172.31.255.1
/interface/bridge/add name=containers
/ip/address/add address=172.31.255.1/24 interface=containers
/interface/bridge/port/add bridge=containers interface=veth-s5m
/ip/firewall/nat/add chain=srcnat action=masquerade src-address=172.31.255.0/24

/container/envs/add list=ENV_S5M key=S5M_ADMIN_USER value="admin"
/container/envs/add list=ENV_S5M key=S5M_ADMIN_PASSWORD value="REPLACE_WITH_UNIQUE_16+_CHAR_PASSWORD"
/container/envs/add list=ENV_S5M key=S5M_ADDR value=":8081"
/container/envs/add list=ENV_S5M key=S5M_DATA_DIR value="/data"
/container/envs/add list=ENV_S5M key=MIHOMO_API value="http://127.0.0.1:9090"

/container/mounts/add list=MOUNT_S5M src=disk1/s5m-mihomo/data dst=/data
/container/config/set tmpdir=disk1/tmp
# Upload the matching Release TAR to disk1/s5m-mihomo/s5m-mihomo-arm64.tar first.
/container/add file=disk1/s5m-mihomo/s5m-mihomo-arm64.tar interface=veth-s5m root-dir=disk1/s5m-mihomo/root mountlists=MOUNT_S5M envlists=ENV_S5M name=s5m-mihomo start-on-boot=yes logging=yes
/container/start [find where name="s5m-mihomo"]

/ip/firewall/nat/add chain=dstnat action=dst-nat dst-address=ROUTER_LAN_IP protocol=tcp dst-port=8080 to-addresses=172.31.255.2 to-ports=8081
/ip/firewall/nat/add chain=dstnat action=dst-nat dst-address=ROUTER_LAN_IP protocol=tcp dst-port=7890 to-addresses=172.31.255.2 to-ports=7890
```

Open `http://ROUTER_LAN_IP:8080`. Configure clients or RouterOS policy routing to use `172.31.255.2:7890`. DNS is `172.31.255.2:5353`; add explicit TCP/UDP firewall/NAT rules if exposing it. Never expose Mihomo controller port `9090`.

## DNS interception and leak guardrails

The unprivileged Go management listener uses container port 8081 (host/LAN example port 8080). The container DNS listener is `172.31.255.2:5353` in the example above. It does not listen on port 53. RouterOS must either hand this address to LAN clients through DHCP or redirect clients' conventional DNS traffic to it. The following example assumes the RouterOS interface list `LAN` exists and the container VETH address is `172.31.255.2`; replace both for your installation.

Redirect both UDP and TCP DNS requests from LAN clients to the container. Place these rules before any broader destination-NAT rules that could accept, return, or otherwise divert the same traffic:

```routeros
/ip firewall nat
add chain=dstnat in-interface-list=LAN protocol=udp dst-port=53 action=dst-nat to-addresses=172.31.255.2 to-ports=5353 comment="S5M DNS UDP"
add chain=dstnat in-interface-list=LAN protocol=tcp dst-port=53 action=dst-nat to-addresses=172.31.255.2 to-ports=5353 comment="S5M DNS TCP"
```

For a fail-closed IPv4 baseline, add forward-chain drops for DNS and encrypted DNS ports. The redirected port-53 packets have already been translated to destination port 5353, so these drops catch port-53 traffic that did not match the redirect. Port 853 covers common DoT/DoQ deployments. Place these drops before broad forward-chain accept or FastTrack rules:

```routeros
/ip firewall filter
add chain=forward in-interface-list=LAN protocol=udp dst-port=53 action=drop comment="Block LAN DNS bypass UDP"
add chain=forward in-interface-list=LAN protocol=tcp dst-port=53 action=drop comment="Block LAN DNS bypass TCP"
add chain=forward in-interface-list=LAN protocol=udp dst-port=853 action=drop comment="Block LAN DoQ bypass"
add chain=forward in-interface-list=LAN protocol=tcp dst-port=853 action=drop comment="Block LAN DoT bypass"
```

If IPv6 forwarding is enabled, either build and test an equivalent IPv6 DNS interception path to a reachable IPv6 DNS listener, or block forwarded IPv6 DNS and DoT/DoQ so clients cannot silently bypass the IPv4 resolver:

```routeros
/ipv6 firewall filter
add chain=forward in-interface-list=LAN protocol=udp dst-port=53 action=drop comment="Block IPv6 DNS bypass UDP"
add chain=forward in-interface-list=LAN protocol=tcp dst-port=53 action=drop comment="Block IPv6 DNS bypass TCP"
add chain=forward in-interface-list=LAN protocol=udp dst-port=853 action=drop comment="Block IPv6 DoQ bypass"
add chain=forward in-interface-list=LAN protocol=tcp dst-port=853 action=drop comment="Block IPv6 DoT bypass"
```

These are example rules, not a complete firewall policy. Confirm the firewall permits LAN-to-container TCP/UDP 5353 after destination NAT. Check rule order, interface-list membership, existing FastTrack and policy-routing rules, and connection tracking on the actual router before applying them. After changing NAT rules, clear or wait out affected connection-tracking entries. Test UDP and TCP DNS from a LAN client and verify the counters on the redirect and drop rules.

**Limit:** blocking port 53 and 853 does not block DNS-over-HTTPS or DNS-over-QUIC carried over other ports (commonly TCP/UDP 443). Those transports cannot be reliably identified by port alone. A strict no-bypass policy needs an explicit egress allowlist or application-aware policy; do not describe port-53/853 filtering alone as complete DNS leak prevention. RouterOS hardware/version acceptance is still required.

## Offline image import

1. Open [GitHub Releases](https://github.com/Tony855/S5M-Mihomo/releases).
2. Download the TAR matching the router CPU architecture: `linux-arm64` or `linux-amd64`.
3. Verify the Release `SHA256SUMS` on a trusted Linux/desktop computer before transferring the TAR.
4. Upload the verified TAR to the RouterOS disk, for example `disk1/s5m-mihomo/s5m-mihomo-arm64.tar`.
5. Create the container with `file=disk1/s5m-mihomo/s5m-mihomo-arm64.tar`; do not use `remote-image=`.

For x86 RouterOS, use the `linux-amd64` asset and adjust the archive path. The RouterOS version must support the `envlists` and `mountlists` syntax used above (RouterOS 7.21+).

## Limits
- No ARM32v5 image is published.
- This RouterOS profile does not use Mihomo TUN; use VETH and RouterOS routing/firewall policy.
- Hardware validation depends on the router model, RouterOS version, RAM and attached storage. CI cannot certify a physical RouterOS device.
