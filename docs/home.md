# The home network

Bield is normally only on your tailnet, where Tailscale says who everyone is. It can also be served on your home network, for devices that don't have Tailscale. People sign in there with a password, over HTTPS, and get the same role they have on the tailnet: an admin can do everything, terminals included.

It's off unless you turn it on, and it changes nothing on the tailnet: nobody needs a password there, and a password doesn't work there.

> [!WARNING]
> With this on, an admin's password is enough to open a shell on every machine Bield has SSH access to, from any device that can reach the address. Use a long, random one from a password manager. Never forward the port from the internet. If guests or smart devices share your network, block them from this address on your router.

## Setting it up

You need a domain on Cloudflare, and a machine at home that runs Bield.

1. **Pick a name** in your domain, such as `netdash.home.example.com`, and add one A record for it in Cloudflare, with the proxy off, that points at the machine's address on your network, such as `192.168.1.10`. Reserve that address on your router, so it doesn't change. The record is public, but the address only means something on your network.
2. **Make an API token** in the Cloudflare dashboard, under **My Profile > API Tokens**, with **Zone > Zone > Read** and **Zone > DNS > Edit** on that one domain. Bield uses it to prove to [Let's Encrypt](https://letsencrypt.org) that the name is yours: it adds a TXT record, and deletes it again within minutes. Bield agrees to Let's Encrypt's [terms](https://letsencrypt.org/repository/) for you.
3. **Tell Bield**, in `.env` for `compose.lan.yaml` or as environment variables:

   ```sh
   BIELD_HOME_LISTEN=192.168.1.10:443
   BIELD_HOME_NAME=netdash.home.example.com
   BIELD_CLOUDFLARE_TOKEN=...
   ```

   `BIELD_CLOUDFLARE_TOKEN_FILE` names a file that holds the token instead. Bield doesn't start if the machine doesn't have the address. A port under 1024 needs root or `CAP_NET_BIND_SERVICE`, which the image from `Dockerfile.local` has.

4. **Set a password** for someone who has a role, on the machine Bield runs on:

   ```sh
   bield admin set-password alice@example.com
   docker compose -f compose.lan.yaml exec bield bield admin set-password alice@example.com   # in Docker
   ```

The first certificate takes about a minute after Bield starts. Bield renews it by itself, and tries again later if that fails, which its log shows.

## The same address away from home

If your router, or another machine at home, is a [Tailscale subnet router](https://tailscale.com/kb/1019/subnets) for your home network, the same record works on your tailnet from anywhere: the traffic goes home through it, and you sign in with the same password. The route has to be advertised and approved in the Tailscale admin console. Without one, use Bield's own tailnet name when you're away, which needs no password.

If a subnet router also lets devices at home reach the tailnet, Bield may take all of them for the router itself, and its owner. Tag the router's node in Tailscale, so that it belongs to no one and Bield treats those devices as anonymous.

Leave the **Public URL** setting empty, or on an address that Bield has on the tailnet. The agents of the tailnet's machines report to it, and they can't do that over the home network with the same command.

## Signing in

- A browser stays signed in for 7 days, or until you choose **Sign out** in the menu at the foot of the sidebar.
- Setting a new password, removing it with `bield admin remove-password`, or taking the person's role away signs them out everywhere at once.
- One address gets 5 tries, and then one every 10 seconds. Sign-ins go in the activity log, and refused ones in Bield's own log.

## What doesn't work there

- [VS Code](vscode.md) in the browser, which is only on the tailnet.

## Agents without Tailscale

If Bield also lists your network's devices from [Firewalla](lan.md), a machine without Tailscale can run [the agent](agent.md) and report over the home network: Linux with systemd, macOS or Windows.

1. Open **Devices > Local network**, and press **Add agent** on the machine's row, or open the machine and press **Install the agent**.
2. Run the command it shows on that machine, within an hour.

The machine then has its CPU, memory, disk, network and history on its own page, its CPU and disk on the map, and alerts when it's short of disk or memory, too busy, or its agent stops.

How Bield knows which machine it is:

- Each command is for one device. It's refused unless it comes from the address where Firewalla sees that device. If the address just changed, try again in a minute.
- The agent trades the command's code for a secret of its own, which it sends over HTTPS. From then on the secret says which machine it is, so its address can change.
- That's weaker than on the tailnet, where Tailscale says which machine sent a report. Someone who copies the secret can send made-up numbers for that one machine, and nothing else: it can't sign in, read anything or report for another machine. **Revoke agent** on the machine's page stops it at once.

A machine that's on the tailnet too can use this if it can't open Bield's tailnet address, such as without MagicDNS: choose **Use the home network address** in its install dialog. Its device page then shows what that agent reports. History from an earlier agent isn't shown while this one is in use.

For terminals, files, Docker, VS Code, its desktop and installing the agent without copying a command, [set up SSH access](ssh.md#machines-on-the-local-network) on the machine's page. AI usage still needs the machine on the tailnet.
