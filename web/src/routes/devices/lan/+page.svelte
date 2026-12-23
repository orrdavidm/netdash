<!--
	The devices on the local network that Firewalla sees, whether or not
	they're on the tailnet: which are online, their addresses, and the tailnet
	device each one is. Admins can wake one and change its settings.
-->
<script lang="ts">
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import Network from '@lucide/svelte/icons/network';
	import Settings2 from '@lucide/svelte/icons/settings-2';
	import { resolve } from '$app/paths';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import type { LANDevice } from '#lib/api/types.js';
	import AddAgent from '#lib/devices/AddAgent.svelte';
	import { plural, since } from '#lib/format.js';
	import LANSettingsDialog from '#lib/lan/LANSettingsDialog.svelte';
	import WakeButton from '#lib/lan/WakeButton.svelte';
	import { live } from '#lib/live.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import PageHeader from '#lib/ui/PageHeader.svelte';
	import Segmented from '#lib/ui/Segmented.svelte';
	import Select from '#lib/ui/Select.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';

	type Filter = 'all' | 'online' | 'offline' | 'lan-only';

	let filter: Filter = $state('all');
	/** The Firewalla group to show, or '' for every device. */
	let groupChoice = $state('');
	/** The device whose settings are open. */
	let editing = $state<LANDevice | null>(null);
	let editOpen = $state(false);

	const enabled = $derived(live.snapshot?.hub.lan ?? false);
	const all = $derived(live.snapshot?.lan ?? []);
	const groups = $derived([...new Set(all.map((d) => d.group).filter((g) => !!g))].sort());
	const group = $derived(groups.includes(groupChoice) ? groupChoice : '');
	const grouped = $derived(group ? all.filter((d) => d.group === group) : all);
	const shown = $derived(
		grouped.filter(
			(d) =>
				filter === 'all' ||
				(filter === 'online' && d.online) ||
				(filter === 'offline' && !d.online) ||
				(filter === 'lan-only' && !d.deviceId)
		)
	);
	const now = $derived(live.snapshot ? Date.parse(live.snapshot.generatedAt) : Date.now());
	const names = $derived(new Map((live.snapshot?.devices ?? []).map((d) => [d.id, d.name])));
	const collector = $derived(live.snapshot?.collectors.find((c) => c.name === 'Firewalla devices'));

	const options = $derived([
		{ value: 'all' as Filter, label: `All ${grouped.length}` },
		{ value: 'online' as Filter, label: `Online ${grouped.filter((d) => d.online).length}` },
		{ value: 'offline' as Filter, label: `Offline ${grouped.filter((d) => !d.online).length}` },
		{
			value: 'lan-only' as Filter,
			label: `Not on the tailnet ${grouped.filter((d) => !d.deviceId).length}`
		}
	]);

	function edit(d: LANDevice) {
		editing = d;
		editOpen = true;
	}

	function subtitle(d: LANDevice) {
		return [d.vendor, d.group].filter((x) => !!x).join(' · ');
	}
</script>

<a
	href={resolve('/devices')}
	class="mb-4 inline-flex items-center gap-1.5 text-[13px] text-fg-subtle transition-colors hover:text-fg pointer-coarse:-mt-2 pointer-coarse:mb-2 pointer-coarse:py-2"
>
	<ArrowLeft class="size-3.5" /> Devices
</a>
<PageHeader
	title="Local network"
	description={!live.snapshot
		? 'Connecting to the hub…'
		: enabled
			? `${plural(all.length, 'device')} that Firewalla sees on the local network, ${all.filter((d) => d.online).length} online now.`
			: "Bield doesn't read the local network yet."}
>
	{#snippet actions()}
		{#if enabled}
			{#if groups.length}
				<Select
					bind:value={() => group, (v) => (groupChoice = v)}
					class="h-7.5! w-auto min-w-28 text-[13px]!"
					aria-label="Group"
				>
					<option value="">Any group</option>
					{#each groups as g (g)}
						<option value={g}>{g}</option>
					{/each}
				</Select>
			{/if}
			<Segmented bind:value={filter} {options} label="Show devices" />
		{/if}
	{/snippet}
</PageHeader>

{#if collector?.state === 'failing'}
	<p class="mb-4 rounded-lg border border-line bg-raised px-3 py-2.5 text-[13px] text-amber-fg">
		Bield can't reach Firewalla right now, so this list may be out of date.
		<AdminOnly>{collector.error}</AdminOnly>
	</p>
{/if}

<Card>
	{#if !live.snapshot}
		{#each [1, 2, 3] as i (i)}
			<div class="flex items-center gap-3 border-b border-line px-4 py-3 last:border-0">
				<Skeleton class="size-2" />
				<div class="flex-1 space-y-1.5">
					<Skeleton class="h-4 w-40" />
					<Skeleton class="h-3 w-56" />
				</div>
			</div>
		{/each}
	{:else if !enabled}
		<EmptyState title="No local network" icon={Network}>
			Set <code class="font-mono text-[12px]">BIELD_FIREWALLA_DOMAIN</code> and a token from the Firewalla
			MSP portal on the hub, and Bield lists every device Firewalla sees.
		</EmptyState>
	{:else if shown.length === 0}
		<EmptyState title="No devices here" icon={Network}>
			{all.length
				? 'No device matches these filters now.'
				: "Firewalla hasn't listed any devices yet."}
		</EmptyState>
	{:else}
		<ul class="divide-y divide-line">
			{#each shown as d (d.id)}
				<li
					id={d.id}
					class="flex scroll-mt-20 flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5"
				>
					<span class="w-2 shrink-0"><StatusDot status={d.status} class="block" /></span>
					<span class="min-w-0 flex-1">
						<a
							href={resolve('/devices/lan/[mac]', { mac: d.mac })}
							class="block truncate text-[13px] leading-5 font-medium text-fg hover:underline pointer-coarse:-my-1 pointer-coarse:py-1"
						>
							{d.name}
						</a>
						<span class="block truncate text-[12px] leading-4 text-fg-faint">
							{#if d.agent}
								{d.agent.stale ? 'Agent stopped reporting' : 'Agent'} ·
							{/if}
							{subtitle(d) || (d.deviceId ? 'On the tailnet' : 'Unknown maker')}
						</span>
					</span>
					<span class="w-32 shrink-0 font-mono text-[12px] text-fg-muted max-sm:hidden">
						{d.ip || '—'}
					</span>
					<span class="w-36 shrink-0 font-mono text-[11px] text-fg-faint max-xl:hidden">
						{d.mac}
					</span>
					<span class="w-28 shrink-0 text-[12px] max-md:hidden">
						{#if d.status === 'attention'}
							<span class="text-amber">{d.statusReason}</span>
						{:else if d.online}
							<span class="text-fg-muted">Online</span>
						{:else}
							<span class="text-fg-faint">
								Offline{d.lastSeen ? ` ${since(d.lastSeen, now)}` : ''}
							</span>
						{/if}
					</span>
					<span class="w-36 shrink-0 truncate text-[12px] max-md:hidden">
						{#if d.deviceId}
							<a
								href={resolve('/devices/[id]', { id: d.deviceId })}
								class="text-fg-muted underline decoration-line-heavy underline-offset-4 hover:text-fg"
							>
								{names.get(d.deviceId) ?? 'On the tailnet'}
							</a>
						{:else}
							<span class="text-fg-faint">Not on the tailnet</span>
						{/if}
					</span>
					<AdminOnly>
						<span class="flex w-40 shrink-0 justify-end gap-1">
							{#if live.snapshot.hub.lanAgents && d.online && !d.deviceId && !d.agent}
								<AddAgent lan={d} label="Add agent" size="xs" variant="ghost" />
							{/if}
							{#if !d.online}
								<WakeButton mac={d.mac} name={d.name} />
							{/if}
							<Button
								size="xs"
								variant="ghost"
								aria-label="Settings for {d.name}"
								onclick={() => edit(d)}
							>
								<Settings2 class="size-3.5" />
							</Button>
						</span>
					</AdminOnly>
				</li>
			{/each}
		</ul>
	{/if}
</Card>
{#if enabled}
	<p class="mt-4 text-[13px] text-fg-subtle">
		Bield reads this list from Firewalla's MSP API every minute and only ever reads. A device that's
		on the tailnet too is matched by the address Bield reaches it at, or by its name. Wake only
		works for machines whose network card is set up for Wake-on-LAN, and Bield has to run on the
		local network with host networking.
	</p>
{/if}

{#if editing}
	<LANSettingsDialog device={editing} bind:open={editOpen} />
{/if}
