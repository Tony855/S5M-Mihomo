# RouterOS Container deployment

This image runs as one RouterOS container connected through VETH. RouterOS supports ARM64 and x86 container images. This project publishes `linux/arm64` and `linux/amd64`; EN7562CT devices such as hEX Refresh are ARM32v5-only and are not supported.

## Runtime profile
- Keep Mihomo `tun.enable: false`. The image does not assume RouterOS passes `/dev/net/tun`, `CAP_NET_ADMIN`, or host route control.
- RouterOS owns VETH, routes, firewall, NAT and policy routing. Mihomo listens on mixed proxy port `7890` and DNS `5353`.
- Go and Mihomo are S6-supervised in the same image; no Agent container is required.
- Persist `/data` on external storage. MikroTik recommends fast external storage for container layers and volumes.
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
/container/envs/add list=ENV_S5M key=S5M_ADDR value=":80"
/container/envs/add list=ENV_S5M key=S5M_DATA_DIR value="/data"
/container/envs/add list=ENV_S5M key=MIHOMO_API value="http://127.0.0.1:9090"

/container/mounts/add list=MOUNT_S5M src=disk1/s5m-mihomo/data dst=/data
/container/config/set registry-url=https://ghcr.io tmpdir=disk1/tmp
/container/add remote-image=tony855/s5m-mihomo:latest interface=veth-s5m root-dir=disk1/s5m-mihomo/root mountlists=MOUNT_S5M envlist=ENV_S5M name=s5m-mihomo start-on-boot=yes logging=yes
/container/start [find where name="s5m-mihomo"]

/ip/firewall/nat/add chain=dstnat action=dst-nat dst-address=ROUTER_LAN_IP protocol=tcp dst-port=8080 to-addresses=172.31.255.2 to-ports=80
/ip/firewall/nat/add chain=dstnat action=dst-nat dst-address=ROUTER_LAN_IP protocol=tcp dst-port=7890 to-addresses=172.31.255.2 to-ports=7890
```

Open `http://ROUTER_LAN_IP:8080`. Configure clients or RouterOS policy routing to use `172.31.255.2:7890`. DNS is `172.31.255.2:5353`; add explicit TCP/UDP firewall/NAT rules if exposing it. Never expose Mihomo controller port `9090`.

## Offline image import
```sh
docker buildx build --platform linux/arm64 --output=type=docker -t s5m-mihomo:arm64 .
docker save s5m-mihomo:arm64 -o s5m-mihomo-arm64.tar
```
For x86 RouterOS use `--platform linux/amd64`. Create the container with `file=disk1/s5m-mihomo-arm64.tar` instead of `remote-image=...`.

## Limits
- No ARM32v5 image is published.
- This RouterOS profile does not use Mihomo TUN; use VETH and RouterOS routing/firewall policy.
- Hardware validation depends on the router model, RouterOS version, RAM and attached storage. CI cannot certify a physical RouterOS device.
