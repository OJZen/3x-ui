# Tsubasa on Linux

3x-ui can manage one local Tsubasa inbound through a dedicated systemd service. Use the official [Tsubasa v312.25 release](https://github.com/AFK-in-RL/tsubasa/releases/tag/v312.25) for Linux amd64 or arm64, verify its SHA-256 checksum, and install its `tsubasa-tun` executable at `/usr/local/bin/tsubasa-tun`. Its [PolyForm Noncommercial license](https://polyformproject.org/licenses/noncommercial/1.0.0) applies to the core.

Install [x-ui-tsubasa.service](x-ui-tsubasa.service) in `/etc/systemd/system/` and run `systemctl daemon-reload`. Replace the unit with this copy if upgrading an earlier Tsubasa installation. The 3x-ui service starts it when a Tsubasa inbound has an enabled client and stops it when the panel service stops. Uninstalling 3x-ui removes the unit and its configuration directory. The Tsubasa service needs `/dev/net/tun` and manages forwarding and NAT using the capabilities in its unit.

After replacing the executable on an existing installation, run `systemctl try-restart x-ui-tsubasa.service` to load it in an active service.

1. In **Inbounds**, add protocol **tsubasa** on the local panel. Set the desired UDP port and a private IPv4 tunnel gateway ending in `.1/24`. Use a subnet that is free on the server. Set a custom share address if clients reach a different host name than the panel.
2. Attach a client under **Clients**. Leave expiry unset or set a date. After the inbound shows **Running**, copy its `tsubasa://` link or open the client subscription page and import the link into [yamabiko](https://github.com/AFK-in-RL/yamabiko). The link contains the client credential.
3. Disable or detach a client to revoke it. The panel reconciles changes every three seconds and reloads the peer file through a Unix socket in its private state directory.

The initial integration supports 64 attached clients and shows live counters for the running core. The gateway enables FEC to match Yamabiko's default. Persistent traffic accounting, client quota enforcement, remote node deployment, and Clash/Xray subscription conversion are deferred. If the core reports an error, inspect the service journal with `journalctl -u x-ui-tsubasa.service -e`.
