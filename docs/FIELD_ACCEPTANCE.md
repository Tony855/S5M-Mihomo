# S5M-Mihomo field acceptance runbook

This runbook separates repeatable CI evidence from acceptance that requires the target RouterOS device or Linux Docker host. Do not mark hardware acceptance complete from GitHub Actions alone.

## 1. Record the candidate

Record all of the following before testing:

- Image tag and immutable image digest (prefer the multi-platform index digest).
- RouterOS version and exact router model, or Linux distribution/kernel and Docker Engine version.
- CPU architecture, available RAM, and storage type/filesystem.
- Whether this is a clean install or an upgrade from an existing root-owned `/data` volume.
- Compose files and environment variables used. Never include passwords, JWTs, API secrets, or exported database contents in the report.

Run the image by immutable digest where possible. For a multi-platform image, record the index digest and the platform-specific image selected by the runtime.

## 2. Linux Docker host: default profile

From the repository root:

```sh
S5M_ADMIN_PASSWORD='use-a-unique-test-password' docker compose config
```

Confirm the rendered default service:

- Publishes Web, mixed proxy, and DNS ports only on loopback unless an intentional trusted LAN bind is configured.
- Has no `privileged`, `cap_add`, `devices`, or `/dev/net/tun` entry.
- Does not publish the Mihomo controller port 9090.
- Maps host Web port 8080 to container port 8081.

For an already-running test deployment, verify both long-running processes use UID 10001 and have no effective capabilities:

```sh
docker exec s5m-mihomo sh -c '
  for name in s5m-mihomo mihomo; do
    pid=$(pidof "$name") || exit 1
    pid=${pid%% *}
    awk -v name="$name" "
      /^Uid:/ { if (\$2 != 10001) exit 1; uid=1 }
      /^CapEff:/ { if (\$2 != \"0000000000000000\") exit 1; cap=1 }
      END { if (!uid || !cap) exit 1 }
    " "/proc/$pid/status" || exit 1
  done
'
```

Check the data directory and sensitive files are owned by 10001 and are not group/world accessible. Do not run broad recursive chmod/chown commands manually against a production volume; the image performs its migration during initialization.

## 3. Linux Docker host: opt-in TUN profile

TUN is not part of the default profile. Run this only on a Linux host and only against a disposable test deployment first.

Host prerequisites:

```sh
test -c /dev/net/tun
docker info >/dev/null
S5M_ADMIN_PASSWORD='use-a-unique-test-password' docker compose -f docker-compose.yml -f docker-compose.tun.yml config
```

Confirm the merged TUN configuration adds only the documented `NET_ADMIN` capability and `/dev/net/tun` device to the service. Start the test deployment with the same two Compose files, then verify:

1. `/dev/net/tun` is a character device inside the container.
2. Mihomo runs as UID 10001.
3. Mihomo has `NET_ADMIN` effective and no other effective capability bits.
4. The configured TUN interface exists after publishing a configuration with TUN enabled.
5. The intended routes and policy rules exist on the host and in the container.
6. A client request traverses the intended proxy, while unmatched traffic remains fail-closed.
7. Disabling TUN and restarting returns the host routing state to its pre-test baseline.

Capture `docker inspect`, process `/proc/<pid>/status`, `ip -d link`, `ip route`, `ip rule`, and relevant Mihomo logs. Redact secrets and public client addresses before sharing evidence.

A successful Compose render or capability-only CI test is not proof that the host TUN device, kernel routing, DNS interception, or traffic path works. Do not test routing changes on a remote production host without console/out-of-band recovery.

## 4. RouterOS: VETH and persistent storage

RouterOS uses VETH; do not apply the Linux TUN override and do not enable Mihomo TUN.

Use a disposable directory on the same physical storage/filesystem intended for the S5M data mount. Before upgrading a production data directory, validate storage semantics with a throwaway container and scratch mount:

- The scratch mount supports creating files and directories.
- `chown` to UID/GID 10001 succeeds and persists after container restart.
- `chmod 0700` on directories and `chmod 0600` on files persist after restart.
- A file created as UID 10001 can be reopened, renamed, and removed by that UID.
- SQLite can create and update its database, WAL, and SHM files on that mount.

If any ownership or mode test fails, stop. Do not point the application at that storage and do not allow first-start migration to touch the existing production volume.

After storage passes, use a disposable router or maintenance window to verify:

- Container starts on the intended VETH address and the Go UI is reachable on container port 8081 through the selected LAN mapping.
- Mixed proxy port 7890 is reachable only from the intended client networks.
- UDP and TCP DNS requests reach port 5353; DNS bypass and IPv6 behavior match the router's explicit firewall policy.
- RouterOS NAT, filter, FastTrack, policy-routing, and connection-tracking rules do not bypass the intended path.
- Router reboot and container restart preserve the database, configuration, backups, and file ownership/modes.

Save RouterOS version, model, storage medium, exact sanitized VETH/NAT/filter configuration, rule counters, and client-side DNS/proxy test results. RouterOS rule examples in `docs/ROUTEROS_CONTAINER.md` are templates, not a complete firewall policy.

## 5. Custom encrypted upstream DNS

Run this against a disposable Linux Docker deployment with at least one enabled proxy node. The feature accepts HTTPS DoH and TLS DoT upstreams only; do not use plaintext UDP/TCP DNS endpoints.

In the authenticated management UI:

1. Open configuration management and enter one or two upstreams, one per line. Example:
   `https://dns.google/dns-query`
   `tls://1.1.1.1`
2. Save the settings, then use **Verify and Apply** to publish the generated configuration.
3. Confirm the generated Mihomo configuration places each configured upstream in both `nameserver` and `fallback`, tagged to the `S5M_DNS_EGRESS` proxy group. Confirm no custom upstream is emitted as a direct/plaintext resolver.
4. From a test client, query the published DNS listener over both UDP and TCP:
   `dig @127.0.0.1 -p 5353 example.com`
   `dig +tcp @127.0.0.1 -p 5353 example.com`
   Use the host address/port actually published by the test deployment; the examples assume a local forwarded port.
5. Verify the DNS egress group has a usable selected proxy and requests resolve. Then, on the disposable test instance only, make all DNS egress proxy members unavailable and repeat the queries. They must fail rather than silently fall back to DIRECT or plaintext DNS.
6. Clear the custom upstream field, save, publish again, and confirm the documented built-in encrypted upstream defaults are restored.

Record the sanitized custom upstream scheme/host (omit credentials and query strings), generated resolver/group excerpts, client query results, selected proxy state, and relevant logs. A successful config save or YAML parse alone does not prove upstream reachability or fail-closed runtime behavior.

Do not disable or replace the bootstrap DoT IP resolvers as part of this test. They are deliberately retained to resolve DoH hostnames without introducing a plaintext bootstrap dependency.

## 6. Upgrade and evidence

For an upgrade test, take and verify a restorable backup of the complete data volume first. Test migration using a copy of the existing root-owned volume, not the only production copy. Verify admin login, proxy inventory, configuration generation and publish, backup creation, restore, and restart after migration. Confirm that legacy configuration-history data is removed and the history/rollback API endpoints return HTTP 404.

Acceptance report must label each result as one of:

- **CI verified** — automated GitHub Actions result, architecture, run URL, and commit.
- **Host verified** — exact Linux host/kernel/Docker version and captured command output.
- **RouterOS verified** — exact router model/RouterOS version/storage and captured test evidence.
- **Not tested / blocked** — reason and required hardware or access.

Keep the hardware acceptance issue open until all required target-device tests have evidence. A documentation update or CI pass must not close a hardware blocker.
