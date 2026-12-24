import { resolve } from '$app/paths';
import { isLAN, lanPrefix } from './machine.js';

/** The address of a device's page, on the tailnet or on the local network. */
export function devicePath(id: string): string {
	return isLAN(id)
		? resolve('/devices/lan/[mac]', { mac: id.slice(lanPrefix.length) })
		: resolve('/devices/[id]', { id });
}
