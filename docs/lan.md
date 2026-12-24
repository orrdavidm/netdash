# The local network

Bield normally knows only the machines on your tailnet. With a Firewalla router, it can also list every device on your local network: the TV, the printer, the thermostat, and the machines that are on the tailnet too. It reads them from Firewalla's MSP API, so nothing runs on the Firewalla box itself.

## What you get

- **Devices > Local network** lists every device Firewalla sees, with its name, IP and MAC address, maker, Firewalla group, and when it was last seen. `bield lan` lists them on the command line, and `bield lan show <host>` shows one.
- The **map on Overview** shows them under the tailnet's machines, up to three rows until you ask for the rest. A device that's offline is only counted there, unless you turned on its offline alert, and one that's on the tailnet too shows once, as a machine.
- A device that's on the tailnet too is matched to its tailnet device. Bield matches it by the address it reaches the device at directly, which is its LAN address, or else by name, if exactly one device on each side has that name. The tailnet device's page then shows its LAN IP and MAC address.
- **Offline alerts** for devices that aren't on the tailnet, when Firewalla hasn't seen one for the offline threshold in Settings. They're off by default, since phones and TVs come and go: turn them on per device in its settings. A device that's on the tailnet keeps the tailnet's offline alert.
- **Wake-on-LAN**: admins can wake an offline device from the Local network page, from a tailnet device's page, or with `bield lan wake <host>`. Each wake goes in the activity log.

Viewers see the list too. Changing a device's settings, waking it and [logging in to it over SSH](ssh.md#machines-on-the-local-network) are for admins.

## Setting it up

1. In the Firewalla MSP portal, open **Account Settings > Create New Token** and make a personal access token. Your MSP domain is the portal's address, such as `yourname.firewalla.net`.
2. Give Bield the domain and the token:

   ```sh
   BIELD_FIREWALLA_DOMAIN=yourname.firewalla.net
   BIELD_FIREWALLA_TOKEN_FILE=/run/secrets/firewalla-token
   ```

   `BIELD_FIREWALLA_TOKEN` works instead of the file. It has no flag, so the token never shows in the list of processes.

3. Restart Bield. **Firewalla devices** shows up among the collectors on Overview, and **Local network** on the Devices page.

### In Docker

[`compose.lan.yaml`](../compose.lan.yaml) builds this fork from source with [`Dockerfile.local`](../Dockerfile.local) and runs it in embedded mode with the host's network:

```sh
cp .env.lan.example .env            # fill in the domain and your login
install -m 600 /dev/null firewalla-token
$EDITOR firewalla-token             # paste the token
sudo chown 65532:65532 firewalla-token
docker compose -f compose.lan.yaml up -d --build
docker compose -f compose.lan.yaml logs bield
```

The log has a link to log Bield in to Tailscale the first time, as in [Bield in Docker](docker.md#embedded-mode).

## Wake-on-LAN

A magic packet only reaches the machines on the network Bield is on. Run Bield on a machine on your LAN, with host networking in Docker (`network_mode: host`, which `compose.lan.yaml` sets), not on a server elsewhere.

The packet goes to `255.255.255.255:9` unless `BIELD_WAKE_ADDR` says otherwise. On a machine with more than one network, such as one with Docker bridges, use your LAN's broadcast address, such as `192.168.1.255:9`.

The machine you wake has to have Wake-on-LAN turned on, usually in its firmware settings and its network card's driver (`ethtool -s eth0 wol g` on Linux). Most machines only wake over Ethernet. Sending the packet doesn't mean it woke: watch for it to come online.

## The token

Bield only ever sends GET requests with the token, but the token itself can do more: the MSP API can rename devices and change the box's rules with it. Treat it like a password:

- Keep it in a file only Bield's user can read (`chmod 600`), never in the repository or the compose file.
- Bield never shows it, in the app, the API or its logs.
- If it leaks, delete it in the MSP portal and make a new one.

## What it doesn't do

- It measures only the LAN devices that run [the agent](home.md#agents-without-tailscale), which needs the home network turned on. Terminals, files, Docker, VS Code and desktops need [SSH access](ssh.md#machines-on-the-local-network), which is off until an admin sets it up on the device's page.
- It doesn't scan the network itself. A device Firewalla doesn't see isn't listed.
- It doesn't change anything on the Firewalla.
