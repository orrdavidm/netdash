# Notice

netdash is a modified version of **Bield**, a self-hosted control plane for the machines on a tailnet.

- Original work: Bield, copyright © 2026 The Bield Authors, <https://github.com/manasseh-fikadu/bield>
- Based on Bield 0.12.1 (commit `26229fa`, 2026-12-23), and first on commit `ba1e53814d438f1aecf00ccce41428df97735e59` (2026-12-19)
- Modified by orrdavidm (David), starting 2026-12-20. Source: <https://github.com/orrdavidm/netdash>

netdash is not made, endorsed or supported by the Bield project. Please report problems with netdash's changes to this repository, not to Bield.

## License

Bield is licensed under the GNU Affero General Public License, version 3 ([LICENSE](LICENSE)), and netdash, as a modified version of it, is licensed under the same terms. It comes with no warranty, as sections 15 and 16 of the license say.

The agent in [`agent/`](agent/) is under the MIT License ([agent/LICENSE](agent/LICENSE)), copyright © 2026 The Bield Authors, as in Bield. Third-party code keeps its own licenses, such as those in `web/src/lib/desktop/`.

Section 13 of the AGPL asks that everyone who uses a modified version over a network can get its source. netdash's app links to this repository from the menu at the foot of its sidebar (**Source code (AGPL-3.0)**). If you publish your own changes, point `web/src/lib/source.ts` at your source.

## What netdash changes

These changes were made since 2026-12-20 (see the git history for each one):

- **The home network.** A second listener for devices without Tailscale, with passwords (`internal/store/passwords.go`, `internal/api/session.go`), database migrations of its own (`internal/store/netdash`) and an HTTPS certificate from Let's Encrypt (`internal/lancert`), described in `docs/home.md`.
- **Local network devices from Firewalla.** A new `internal/lan` package reads the devices that a Firewalla box sees from its MSP API, with GET requests only, set up with `BIELD_FIREWALLA_DOMAIN` and a token (`internal/config`, `cmd/bield/serve.go`).
- **Merged device list.** The snapshot has the local network's devices, matched to tailnet devices by their direct LAN address or by name, and a tailnet device links to the LAN device it is (`internal/api/lan.go`, `snapshot.go`, `types.go`).
- **Agents without Tailscale**, which report over the home network (`internal/api/lanagent.go`, `internal/store/enrollment.go`, `web/src/routes/devices/lan/[mac]`).
- **Offline alerts** for devices that are only on the local network, off by default (`internal/api/rules.go`).
- **Wake-on-LAN** for admins, through `POST /api/lan/{mac}/wake`, the app and `bield lan wake`, logged in the activity log (`internal/lan/wake.go`, `internal/api/lan.go`, `internal/cli/lan.go`).
- **Web app**: a Local network page, Wake buttons, LAN settings, and the source link above (`web/src/routes/devices/lan`, `web/src/lib/lan`).
- **SSH access to machines on the local network** without Tailscale, whose host keys an admin has to trust first, for terminals, files, Docker, VS Code and desktops (`internal/ssh/lan.go`, `internal/api/lanssh.go`, `web/src/lib/lan/`).
- **Demo mode** has a made-up local network (`internal/demo/lan.go`).
- **Deployment**: `Dockerfile.local` builds the image from source, and `compose.lan.yaml` runs it on a machine on the LAN (`docs/lan.md`).

Files that netdash changed or added say so in this list. Bield's own copyright notices and license files are kept as they were.
