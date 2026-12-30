# Conflipt

Conflipt is a web console for managing Armbian Wi-Fi IPv4 settings, discovering local devices, and scheduling container IP addresses.

- `just dev` starts the mock environment after `pnpm --dir frontend install --frozen-lockfile`.
- `just verify` runs the project checks.
- `just up` starts the Docker deployment on an Armbian host with Netplan and IPvlan.

Copy `.env.example` to `.env` and set `ADMIN_PASSWORD`. For deployment, also set `WIFI_INTERFACE` and `JOBS_HOME_ADDRESS`. Keep the console on a trusted management network.
