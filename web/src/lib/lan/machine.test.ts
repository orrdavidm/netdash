import { describe, expect, test } from 'bun:test';
import type { Device, LANDevice } from '#lib/api/types.js';
import { isLAN, lanMachine, machines } from './machine.js';

function local(mac: string, more: Partial<LANDevice> = {}): LANDevice {
	return {
		id: `lan:${mac}`,
		mac,
		name: 'nas',
		firewallaName: 'nas',
		ip: '192.168.1.40',
		online: true,
		status: 'online',
		settings: { displayName: '', alertOffline: false, notes: '' },
		...more
	};
}

const ok = { state: 'ok', user: 'alice', port: 22 } as const;

describe('machines', () => {
	const laptop = { id: 'laptop', name: 'laptop' } as Device;

	test.each<{ name: string; lan: LANDevice; want: string[] }>([
		{ name: 'one with SSH access', lan: local('a', { ssh: ok }), want: ['laptop', 'lan:a'] },
		{
			name: 'one whose host key waits for an admin',
			lan: local('a', { ssh: { ...ok, state: 'host-key-new' } }),
			want: ['laptop', 'lan:a']
		},
		{
			name: 'one with Docker, as viewers see it',
			lan: local('a', { docker: true }),
			want: ['laptop', 'lan:a']
		},
		{ name: 'a TV', lan: local('a', { ssh: { state: 'not-set-up' } }), want: ['laptop'] },
		{
			name: "one that's on the tailnet too",
			lan: local('a', { ssh: ok, deviceId: 'laptop' }),
			want: ['laptop']
		}
	])('$name', ({ lan, want }) => {
		expect(machines({ devices: [laptop], lan: [lan] }).map((d) => d.id)).toEqual(want);
	});

	test('nothing before the first snapshot', () => {
		expect(machines(null)).toEqual([]);
	});
});

test('lanMachine keeps what the cards need', () => {
	const d = lanMachine(local('a', { ssh: ok, os: 'windows', docker: true }));
	expect(d).toMatchObject({
		id: 'lan:a',
		os: 'windows',
		ips: ['192.168.1.40'],
		docker: true,
		ssh: ok
	});
	expect(isLAN(d.id)).toBe(true);
	expect(isLAN('n123')).toBe(false);
});
