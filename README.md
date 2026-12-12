# Conflipt

Conflipt is a mobile-friendly React console for scheduling container IPv4 addresses, discovering devices on an Armbian host's Wi-Fi network, and managing the host's IPv4 configuration. Go embeds the frontend and serves it on port 3000 with Docker host networking.

## Develop

Use the Node version in `.nvmrc` and run `pnpm --dir frontend install --frozen-lockfile`. Copy `.env.example` to `.env` and set `ADMIN_PASSWORD` to a password of at least six characters. Run `just dev` for the console at `http://localhost:3000`, `just logs` for backend logs, and `just dev-down` to stop the backend. Development uses simulated devices and a simulated Wi-Fi interface. Run `just verify` for Go tests and vet plus the frontend lint, typecheck, tests, and build.

## Deploy on Armbian

1. Connect the board to Wi-Fi and identify the interface with `ip -br addr`. This release requires an existing Netplan `wifis` definition for the connection. It uses the host Netplan system service and the config under `/etc/netplan`.
2. Check Netplan D-Bus availability from the host with `sudo busctl call io.netplan.Netplan /io/netplan/Netplan io.netplan.Netplan Info`. Set `WIFI_INTERFACE` in `.env`. If the Netplan Wi-Fi definition has a different ID, set `NETPLAN_WIFI_ID` to the ID that manages the selected interface.
3. Set `ADMIN_PASSWORD` and the home address in `.env` as described below. Run `just up` from the checkout to pull the image and start Conflipt. Open the home IP on port 3000. Run `just down` to stop the deployment.

The release workflow uses the lowercase GitHub repository slug as the GHCR image path. The Compose image is `ghcr.io/kyxie/conflipt:latest`.

To run a locally built production image, use `just prod-build && just up never`.

The console container connects to the host system bus as root and receives `NET_RAW` for ARP discovery and `NET_ADMIN` to create an IPvlan interface for the isolated `job-network` container. Jobs require IPvlan support in the Armbian kernel. The console exposes privileged network controls over plain HTTP. Keep port 3000 on a trusted management network and keep credentials in `.env`.

Device discovery uses `arp-scan` on the connected IPv4 subnets of `WIFI_INTERFACE`, up to 4096 addresses in total. The list shows responding devices by IP and MAC, with the manufacturer when its prefix is known. Wi-Fi client isolation and devices outside the local broadcast domain affect visibility.

Use the pencil button in Devices to name, rename, or remove an alias. The app stores aliases by MAC address in the same Docker volume as schedules. A new scan shows each responding device's current IPv4 address beside its alias. A device that changes its Wi-Fi MAC address appears under the new MAC.

Keep a local console available for the first real-device trial. Use a static address outside the DHCP pool or reserve it in the router to avoid collisions. Settings operates on the selected Netplan Wi-Fi definition and its IPv4 addresses, default gateway, and DNS servers. The existing access point configuration, IPv6 settings, and non-default routes are preserved.

## Schedule a container IP address

Jobs opens by default after sign-in. Choose an address mode and enter daily start and end times. A job from `04:00` to `07:00` manages the `job-network` container's IPv4 address during that window and releases it at 07:00. The management console stays on the host's Wi-Fi address. Use Settings for manual changes to the host's IPv4 configuration. A window with an earlier end time runs across midnight. Enabled jobs must use separate windows.

- **Fixed IPv4** assigns the entered IPv4 address for the entire window. Choose an address dedicated to the job and outside the DHCP pool. Fixed jobs assign the address without ARP probing.
- **Follow device MAC** looks up the entered MAC address on the local Wi-Fi network at the start of the window, then repeats the lookup 15 seconds after each completed scan. When the device's IPv4 address changes, the job switches to the newly discovered address. If a scan cannot find a single usable target address, the job releases its address and retries. Sharing an IPv4 address on the same network can disconnect either the device or the container. [RFC 5227](https://www.rfc-editor.org/rfc/rfc5227.html)

The home IP defaults to `192.168.5.66/24` and the schedule uses `America/Toronto`. Set `JOBS_HOME_ADDRESS` to match the host address and subnet, and set `JOBS_TIMEZONE` for a different time zone. Both modes require a usable address in the home subnet that differs from the host address.

Schedules are stored in a Docker volume. The app checks the current window on startup. Pausing or deleting a running job releases its address immediately. The Linux kernel expires the address at the end of the job window even if the scheduler has stopped. A followed address also expires after 45 seconds without a successful lookup.

## API

The console signs in with `POST /api/login` and receives an HttpOnly session cookie. Existing API clients can keep using the `Authorization: Bearer <ADMIN_TOKEN>` header when `ADMIN_TOKEN` is configured. Deployments with just an existing token can sign in with that token. `GET /healthz` returns 204 when the HTTP server is up.

| Method and path | Behavior |
| --- | --- |
| `POST /api/login` | Open a browser session with `{"password":"…"}`. |
| `POST /api/logout` | Revoke the browser session. |
| `GET /api/session` | Return 204 with valid authentication. |
| `GET /api/jobs` | List daily schedules, the home address, the time zone, and run status. |
| `POST /api/jobs` | Create a daily schedule and return the updated list with status 201. |
| `PUT /api/jobs/{id}` | Replace a schedule and return the updated list. |
| `DELETE /api/jobs/{id}` | Delete a schedule and return the updated list. |
| `POST /api/devices/scan` | Run local device discovery and return devices with their saved aliases, subnets, and scan time. |
| `PUT /api/devices/{mac}/alias` | Set the alias for a MAC address with `{"alias":"Office printer"}` or remove it with `{"alias":""}`. Returns the saved alias. |
| `GET /api/network` | Report the Wi-Fi interface, current IPv4 addresses, and latest host change. |
| `POST /api/changes` | Accept a JSON request for an IPv4 trial and return its ID with status 202. |
| `POST /api/changes/{id}/confirm` | Accept confirmation of an active trial. |
| `DELETE /api/changes/{id}` | Request rollback of an active trial. |

A fixed job request uses `{"mode":"fixed","address":"192.168.5.80","start":"04:00","end":"07:00","enabled":true}`. Existing schedules and requests that omit `mode` use fixed mode. A MAC-follow job uses `{"mode":"follow","mac":"02:00:00:00:00:02","start":"04:00","end":"07:00","enabled":true}`. During a running job, `run.applied` reports the assigned IPv4 prefix and `run.jobId` identifies the job using it.

A static request may include an IPv4 gateway and up to four IPv4 DNS servers.

```json
{
  "mode": "static",
  "address": "192.168.5.66/24",
  "gateway": "192.168.5.1",
  "dns": ["192.168.5.1"]
}
```

Use `{"mode":"dhcp"}` for DHCP. After submitting a manual trial, reconnect at the new host IP and sign in again. Once the trial is `awaiting_confirmation`, confirm it before the deadline. The application allows up to 90 seconds for preparation and confirmation. The host has a separate 120-second Netplan rollback timer if the container exits during the trial. Use the local console to verify and restore the configuration if Netplan reports a rollback failure.
