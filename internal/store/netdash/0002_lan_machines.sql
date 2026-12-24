-- The machines on the local network, without Tailscale, that Bield logs in to
-- over SSH. How it logs in is in ssh_access, as for the tailnet's machines.
-- Tailscale says what a tailnet machine runs, and here an admin does.
CREATE TABLE lan_machines (
    device_id TEXT PRIMARY KEY, -- lan: and the MAC address
    os        TEXT NOT NULL     -- as Tailscale names it: linux, macOS, freebsd or windows
) STRICT;
