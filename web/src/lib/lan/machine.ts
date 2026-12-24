import type { Device, LANDevice, Snapshot } from '#lib/api/types.js';

// Bield can log in to machines on the local network that aren't on the
// tailnet. What works over SSH takes a tailnet device, so these make one of
// a machine on the local network.

/** What the IDs of devices on the local network start with, before the MAC address. */
export const lanPrefix = 'lan:';

/** Whether a device's ID is of one on the local network. */
export function isLAN(id: string): boolean {
	return id.startsWith(lanPrefix);
}

/** A device on the local network as the cards and pages of a tailnet device take it. */
export function lanMachine(d: LANDevice): Device {
	return {
		id: d.id,
		name: d.name,
		hostName: d.firewallaName,
		dnsName: '',
		os: d.os ?? '',
		kind: 'other',
		ips: d.ip ? [d.ip] : [],
		tags: [],
		online: d.online,
		status: d.status,
		statusReason: d.statusReason ?? '',
		path: { kind: d.online ? 'direct' : 'offline' },
		measuredBy: d.metrics ? 'agent' : undefined,
		metrics: d.metrics,
		info: d.info,
		agent: d.agent,
		settings: {
			displayName: d.settings.displayName,
			alertOffline: d.settings.alertOffline,
			alertRelayed: false,
			alertPings: false,
			thresholds: {},
			notes: d.settings.notes
		},
		ssh: d.ssh,
		rxBytes: 0,
		txBytes: 0,
		docker: d.docker ?? false
	};
}

/**
 * The tailnet's devices, and then the machines on the local network that
 * Bield logs in to. Most devices there are phones, TVs and the like, so one
 * is only a machine once an admin sets up SSH access.
 */
export function machines(s: Pick<Snapshot, 'devices' | 'lan'> | null | undefined): Device[] {
	if (!s) {
		return [];
	}
	const local = s.lan.filter(
		(d) => !d.deviceId && (d.docker || (d.ssh && d.ssh.state !== 'not-set-up'))
	);
	return [...s.devices, ...local.map(lanMachine)];
}
