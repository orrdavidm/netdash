import { describe, expect, test } from 'bun:test';
import type { LANDevice } from '#lib/api/types.js';
import { lanSummary, mapped } from './lan.js';

function device(id: string, over: Partial<LANDevice> = {}, alertOffline = false): LANDevice {
	return {
		id,
		mac: id,
		name: id,
		firewallaName: id,
		online: true,
		status: 'online',
		settings: { displayName: '', alertOffline, notes: '' },
		...over
	};
}

const devices = [
	device('tv'),
	device('laptop', { deviceId: 'n1' }),
	device('phone', { online: false, status: 'offline' }),
	device('nas', { online: false, status: 'offline' }, true)
];

describe('mapped', () => {
	test('leaves out machines on the tailnet, and offline devices nobody watches', () => {
		expect(mapped(devices).map((d) => d.id)).toEqual(['tv', 'nas']);
	});
});

describe('lanSummary', () => {
	test('counts the devices that are not machines on the map', () => {
		expect(lanSummary(devices)).toBe('1 online, 2 offline');
	});

	test('says nothing of offline devices when there are none', () => {
		expect(lanSummary([device('tv')])).toBe('1 online');
	});
});
