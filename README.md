# Conflipt

Conflipt is a mobile-friendly React console for discovering devices on an Armbian host's Wi-Fi network and changing the host's IPv4 configuration. Go embeds the frontend and serves it on port 3000 with Docker host networking.

## Develop

Use the Node version in `.nvmrc` and run `pnpm --dir frontend install --frozen-lockfile`. Copy `.env.example` to `.env` and set `ADMIN_PASSWORD` to a password of at least six characters. Run `just dev` for the console at `http://localhost:3000`, `just logs` for backend logs, and `just dev-down` to stop the backend. Development uses simulated devices and a simulated Wi-Fi interface. Run `just verify` for Go tests and vet plus the frontend lint, typecheck, tests, and build.

## Deploy on Armbian

1. Connect the board to Wi-Fi and identify the interface with `ip -br addr`. This release requires an existing Netplan `wifis` definition for the connection. It uses the host Netplan system service and the config under `/etc/netplan`.
2. Check Netplan D-Bus availability from the host with `sudo busctl call io.netplan.Netplan /io/netplan/Netplan io.netplan.Netplan Info`. Set `WIFI_INTERFACE` in `.env`. If the Netplan Wi-Fi definition has a different ID, set `NETPLAN_WIFI_ID` to the ID that manages the selected interface.
3. Set `ADMIN_PASSWORD` in `.env`. Run `just prod-build` and `just prod-run` from the checkout. Open `http://<wifi-ip>:3000` from the phone. For a published image, use `docker compose pull && docker compose up -d`. GHCR packages are private on first publish. Use a package read token or make the package public for an anonymous pull.

The release workflow uses the lowercase GitHub repository slug as the GHCR image path. The Compose image is `ghcr.io/kyxie/conflipt:latest`.

The container connects to the host system bus as root and receives `NET_RAW` for ARP discovery. The console exposes privileged network controls over plain HTTP. Keep port 3000 on a trusted management network and keep credentials in `.env`.

Device discovery uses `arp-scan` on the connected IPv4 subnets of `WIFI_INTERFACE`, up to 4096 addresses in total. The list shows responding devices by IP and MAC, with the manufacturer when its prefix is known. Wi-Fi client isolation and devices outside the local broadcast domain affect visibility.

Keep a local console available for the first real-device trial. Use a static address outside the DHCP pool or reserve it in the router to avoid collisions. The first release operates on the selected Netplan Wi-Fi definition and its IPv4 addresses, default gateway, and DNS servers. The existing access point configuration, IPv6 settings, and non-default routes are preserved.

## API

The console signs in with `POST /api/login` and receives an HttpOnly session cookie. Existing API clients can keep using the `Authorization: Bearer <ADMIN_TOKEN>` header when `ADMIN_TOKEN` is configured. Deployments with just an existing token can sign in with that token. `GET /healthz` returns 204 when the HTTP server is up.

| Method and path | Behavior |
| --- | --- |
| `POST /api/login` | Open a browser session with `{"password":"…"}`. |
| `POST /api/logout` | Revoke the browser session. |
| `GET /api/session` | Return 204 with valid authentication. |
| `POST /api/devices/scan` | Run local device discovery and return devices, subnets, and scan time. |
| `GET /api/network` | Report the Wi-Fi interface, current IPv4 addresses in CIDR notation, and latest change. |
| `POST /api/changes` | Accept a JSON request for an IPv4 trial and return its ID with status 202. |
| `POST /api/changes/{id}/confirm` | Accept confirmation of an active trial. |
| `DELETE /api/changes/{id}` | Request rollback of an active trial. |

A static request may include an IPv4 gateway and up to four IPv4 DNS servers.

```json
{
  "mode": "static",
  "address": "192.168.1.30/24",
  "gateway": "192.168.1.1",
  "dns": ["192.168.1.1"]
}
```

Use `{"mode":"dhcp"}` for DHCP. The new address may appear in the router's lease list.

After submitting, reconnect to `http://<new-ip>:3000` and sign in again. Once the trial is `awaiting_confirmation`, confirm the configuration before the deadline. The application allows up to 90 seconds for preparation and confirmation. The host has a separate 120-second Netplan rollback timer if the container exits during the trial. On rollback, reconnect at the previous address. Use the local console to verify and restore the configuration if Netplan reports a rollback failure.
