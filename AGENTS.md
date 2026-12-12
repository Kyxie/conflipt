# Conflipt

Conflipt manages the IPv4 configuration of an Armbian host's Wi-Fi interface.

- The Go HTTP API is in `backend/`. Production embeds the React UI from `frontend/` and serves it on port 3000 with host networking.
- Network changes use the host Netplan D-Bus service. Device discovery uses `arp-scan` on the configured Wi-Fi interface.
- Jobs assign time-limited IPv4 addresses to the isolated `job-network` container over IPvlan. Keep scheduled changes separate from host Netplan trials.
- Preserve the existing Wi-Fi connection, IPv6 configuration, and trial rollback behavior when changing network settings.
- Use `just dev` and `just verify` for development. Both use the mock driver and run without the host D-Bus socket.
- See `README.md` for Armbian deployment and the API contract.
