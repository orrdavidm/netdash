<!--
	A device on the local network, on the network map: its lamp, its name, and
	its address, and if it has an agent, its CPU and disk.
-->
<script lang="ts">
	import { resolve } from '$app/paths';
	import type { LANDevice } from '#lib/api/types.js';
	import { percent, ratio, since } from '#lib/format.js';
	import StatusDot from '#lib/ui/StatusDot.svelte';

	interface Props {
		device: LANDevice;
		/** When "offline for" is measured from, in Unix milliseconds. */
		now: number;
		/** The line to it is lit, since it's being pointed at. */
		lit: boolean;
		/** The map is in another site's frame, so the device opens in a new tab. */
		embedded?: boolean;
		/** Called when pointing at it starts and stops. */
		onlit: (lit: boolean) => void;
	}

	let { device: d, now, lit, embedded = false, onlit }: Props = $props();
</script>

<a
	href={d.agent
		? resolve('/devices/lan/[mac]', { mac: d.mac })
		: `${resolve('/devices/lan')}#${d.id}`}
	target={embedded ? '_blank' : undefined}
	rel={embedded ? 'noopener' : undefined}
	class={[
		'flex h-full flex-col justify-center gap-0.5 rounded-lg border px-3.5 transition-colors duration-[220ms] focus-visible:rounded-lg',
		lit
			? 'border-track-dim bg-hover'
			: d.online
				? 'border-line bg-raised'
				: 'border-line bg-surface'
	]}
	onmouseenter={() => onlit(true)}
	onmouseleave={() => onlit(false)}
	onfocus={() => onlit(true)}
	onblur={() => onlit(false)}
>
	<span class="flex h-4.5 shrink-0 items-center gap-2">
		<StatusDot status={d.status} small />
		<span class="min-w-0 flex-1 truncate text-[13px] leading-4.5 font-medium text-fg">
			{d.name}
		</span>
	</span>
	<span class="flex h-4 shrink-0 justify-between gap-2">
		{#if d.online}
			<span class="shrink-0 font-mono text-[11px] leading-4 text-fg-faint">{d.ip || '—'}</span>
			{#if d.status === 'attention'}
				<span class="truncate text-[12px] leading-4 text-amber">{d.statusReason}</span>
			{:else if d.metrics}
				<span class="truncate font-mono text-[11px] leading-4 text-fg-muted">
					CPU {percent(d.metrics.cpu)} · Disk {percent(
						ratio(d.metrics.disk?.used, d.metrics.disk?.total)
					)}
				</span>
			{:else}
				<span class="truncate text-[12px] leading-4 text-fg-faint">{d.vendor}</span>
			{/if}
		{:else}
			<span class="truncate text-[12px] leading-4 text-red-fg">
				Offline{d.lastSeen ? ` ${since(d.lastSeen, now)}` : ''}
			</span>
		{/if}
	</span>
</a>
