// Which of the local network's devices the map shows.
import type { LANDevice } from '#lib/api/types.js';

/** How many rows of the local network's devices the map shows until someone asks for the rest. */
export const lanRows = 3;

/**
 * The devices to draw: the ones that aren't on the map as machines already,
 * and are online. One that's offline is only drawn if an admin asked for an
 * alert about it, since phones and TVs come and go.
 */
export function mapped(devices: LANDevice[]): LANDevice[] {
	return devices.filter((d) => !d.deviceId && (d.online || d.settings.alertOffline));
}

/** What the local network's node says about the devices that aren't machines on the map. */
export function lanSummary(devices: LANDevice[]): string {
	const others = devices.filter((d) => !d.deviceId);
	const online = others.filter((d) => d.online).length;
	const offline = others.length - online;
	return offline ? `${online} online, ${offline} offline` : `${online} online`;
}
