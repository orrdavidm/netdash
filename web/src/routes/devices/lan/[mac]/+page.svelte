<!--
	A device on the local network: what Firewalla knows about it, and if it has
	an agent, its CPU, memory, disk, history and what's running on it. Admins
	can also set up SSH access, for terminals, files, Docker, VS Code and its
	desktop.
-->
<script lang="ts">
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import Network from '@lucide/svelte/icons/network';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import { lanAgentState } from '#lib/agent.js';
	import { revokeLANAgent } from '#lib/api/client.js';
	import type { DeviceDesktop, DeviceEditor } from '#lib/api/types.js';
	import { levelText } from '#lib/device.js';
	import AddAgent from '#lib/devices/AddAgent.svelte';
	import { sshReady } from '#lib/devices/control.js';
	import DesktopCard from '#lib/devices/DesktopCard.svelte';
	import DeviceActions from '#lib/devices/DeviceActions.svelte';
	import DeviceHistory from '#lib/devices/DeviceHistory.svelte';
	import DiskCard from '#lib/devices/DiskCard.svelte';
	import EditorCard from '#lib/devices/EditorCard.svelte';
	import RunningNow from '#lib/devices/RunningNow.svelte';
	import SSHCard from '#lib/devices/SSHCard.svelte';
	import UsagePanel from '#lib/devices/UsagePanel.svelte';
	import { ago, bytes, dateTime, percent, rate, ratio, shortDuration } from '#lib/format.js';
	import type { HistoryRange } from '#lib/history.js';
	import LANSettingsDialog from '#lib/lan/LANSettingsDialog.svelte';
	import { lanMachine } from '#lib/lan/machine.js';
	import WakeButton from '#lib/lan/WakeButton.svelte';
	import { live } from '#lib/live.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import DataRow from '#lib/ui/DataRow.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import type { UsageMetric } from '#lib/usage.js';

	const device = $derived(live.snapshot?.lan.find((d) => d.mac === page.params.mac));
	const now = $derived(live.snapshot ? Date.parse(live.snapshot.generatedAt) : Date.now());
	const tailnetName = $derived(
		live.snapshot?.devices.find((d) => d.id === device?.deviceId)?.name ?? 'its device page'
	);

	let editing = $state(false);
	let revokeOpen = $state(false);
	let revoking = $state(false);
	let range: HistoryRange = $state('7d');
	let usageOpen = $state(false);
	let usageMetric: UsageMetric = $state('cpu');
	let usageAt = $state<number | null>(null);

	function showUsage(metric: UsageMetric, at: number | null = null) {
		usageMetric = metric;
		usageAt = at;
		usageOpen = true;
	}

	// What the VS Code and desktop cards loaded, for the actions at the top.
	let editor = $state.raw<DeviceEditor | null>(null);
	let desktop = $state.raw<DeviceDesktop | null>(null);

	async function revoke(mac: string) {
		revoking = true;
		try {
			await revokeLANAgent(mac);
			revokeOpen = false;
		} catch {
			// revokeLANAgent showed the error as a toast.
		} finally {
			revoking = false;
		}
	}
</script>

{#snippet stat(label: string, value: string, sub?: string, tone = 'text-fg')}
	<div
		class="-mt-px -ml-px flex min-w-0 flex-col gap-1.5 border-t border-l border-line px-4 py-3.5 sm:px-5"
	>
		<span class="text-[12px] leading-4 text-fg-faint">{label}</span>
		<span class={['truncate font-mono text-[20px] leading-6.5', tone]}>{value}</span>
		{#if sub}
			<span class="truncate text-[12px] leading-4 text-fg-faint">{sub}</span>
		{/if}
	</div>
{/snippet}

<a
	href={resolve('/devices/lan')}
	class="mb-4 inline-flex items-center gap-1.5 text-[13px] text-fg-subtle transition-colors hover:text-fg pointer-coarse:-mt-2 pointer-coarse:mb-2 pointer-coarse:py-2"
>
	<ArrowLeft class="size-3.5" /> Local network
</a>

{#if device}
	{@const d = device}
	{@const machine = lanMachine(d)}
	{@const m = d.metrics}
	{@const limits = live.snapshot!.hub.thresholds}
	{@const memory = ratio(m?.memory?.used, m?.memory?.total)}
	{@const disk = ratio(m?.disk?.used, m?.disk?.total)}
	<div class="mb-5 flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
		<div class="flex min-w-0 flex-col gap-1">
			<h1 class="truncate text-[24px] leading-7.5 font-medium tracking-[-0.02em] text-fg">
				{d.name}
			</h1>
			<p class="flex items-center gap-2 text-[13px] leading-5 text-fg-muted">
				<StatusDot status={d.status} />
				{#if d.status === 'attention'}
					{d.statusReason}
				{:else if d.online}
					Online
				{:else}
					Offline{d.lastSeen ? `, last seen ${ago(d.lastSeen, now)}` : ''}
				{/if}
			</p>
		</div>
		<div class="flex flex-wrap items-center gap-1.5">
			{#if !d.deviceId}
				<DeviceActions device={machine} {editor} {desktop} />
			{/if}
			<AdminOnly>
				{#if !d.online}
					<WakeButton mac={d.mac} name={d.name} size="sm" variant="secondary" />
				{/if}
				{#if d.agent}
					<AddAgent lan={d} label={d.agent.outdated ? 'Update agent' : 'Re-enroll'} />
					<Button variant="ghost" onclick={() => (revokeOpen = true)}>Revoke agent</Button>
				{/if}
				<Button variant="ghost" onclick={() => (editing = true)}>Edit</Button>
			</AdminOnly>
		</div>
	</div>

	{#if d.deviceId}
		<p class="mb-4 rounded-lg border border-line bg-raised px-3 py-2.5 text-[13px] text-fg-muted">
			It's on the tailnet too. See
			<a
				href={resolve('/devices/[id]', { id: d.deviceId })}
				class="text-fg underline decoration-line-heavy underline-offset-4"
			>
				{tailnetName}
			</a> for its history, alerts and everything you can do with it.
		</p>
	{/if}

	<div class="space-y-4">
		{#if m}
			<div
				class={[
					'overflow-hidden rounded-lg border border-line',
					(!d.online || d.agent?.stale) && 'opacity-60'
				]}
			>
				<div class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-5">
					{@render stat(
						'CPU',
						percent(m.cpu, 1),
						m.load ? `Load ${m.load[0].toFixed(2)}` : undefined,
						levelText(m.cpu, limits.cpuWarn)
					)}
					{@render stat(
						'Memory',
						percent(memory),
						`${bytes(m.memory?.used)} of ${bytes(m.memory?.total)}`,
						levelText(memory, limits.memoryWarn)
					)}
					{@render stat(
						'Disk',
						percent(disk),
						m.disk ? `${bytes(m.disk.total - m.disk.used)} free` : undefined,
						levelText(disk, limits.diskWarn, limits.diskCritical)
					)}
					{@render stat('Network', `↓${rate(m.netRx)}`, `↑${rate(m.netTx)}`)}
					{@render stat(
						'Uptime',
						shortDuration(m.uptime),
						m.procs ? `${m.procs} processes` : undefined
					)}
				</div>
			</div>
			<Card>
				<div class="p-4">
					<!-- The hub sends it no pings, so it has no round trip to draw, as the hub itself. -->
					<DeviceHistory
						device={{ ...machine, self: true }}
						bind:range
						onSelect={(ts) => showUsage('cpu', ts)}
					/>
				</div>
			</Card>
			<div class="overflow-hidden rounded-lg border border-line">
				<RunningNow
					deviceId={d.id}
					deviceName={d.name}
					ssh={sshReady(d.ssh)}
					sshUser={d.ssh?.user ?? ''}
					docker={machine.docker}
					units={[]}
					{now}
					onall={() => showUsage('cpu')}
				/>
			</div>
		{:else if d.agent}
			<Card
				title="Waiting for the agent"
				description="The agent enrolled {ago(
					d.agent.enrolledAt,
					now
				)}, and its first heartbeat hasn't come yet."
			>
				<p class="p-4 text-[13px] text-fg-muted">
					On {d.name}, its log says why: on macOS,
					<code class="font-mono text-[12px]">~/Library/Logs/bield-agent.log</code>, and on Linux,
					<code class="font-mono text-[12px]">journalctl --user -u bield-agent</code>.
				</p>
			</Card>
		{:else if !d.deviceId}
			<Card
				title="Install the agent for CPU, memory and disk"
				description="It runs on Linux with systemd, macOS and Windows, and reports over the home network, so the machine doesn't need Tailscale."
			>
				<div class="p-4 text-[13px] text-fg-muted">
					{#if live.snapshot!.hub.lanAgents}
						<AdminOnly>
							<AddAgent lan={d} label="Install the agent" variant="primary" />
							{#snippet fallback()}
								<p>An admin can install the agent here.</p>
							{/snippet}
						</AdminOnly>
					{:else}
						<p>
							Bield has to be on the home network for this: set
							<code class="font-mono text-[12px]">BIELD_HOME_LISTEN</code> and
							<code class="font-mono text-[12px]">BIELD_HOME_NAME</code> on the hub.
						</p>
					{/if}
				</div>
			</Card>
		{/if}

		{#if sshReady(d.ssh) && d.os !== 'windows'}
			<div class="overflow-hidden rounded-lg border border-line">
				<DiskCard device={machine} />
			</div>
		{/if}

		<div class="grid items-start gap-4 lg:grid-cols-2">
			<Card title="Local network">
				<dl>
					<DataRow label="IP">{d.ip || '—'}</DataRow>
					<DataRow label="MAC">{d.mac}</DataRow>
					<DataRow label="Maker">{d.vendor || '—'}</DataRow>
					<DataRow label="Name in Firewalla">{d.firewallaName || '—'}</DataRow>
					<DataRow label="Network">{d.network || '—'}</DataRow>
					<DataRow label="Group">{d.group || '—'}</DataRow>
				</dl>
			</Card>
			{#if d.info && m}
				<Card title="System">
					<dl>
						<DataRow label="Hostname">{d.info.hostname || '—'}</DataRow>
						<DataRow label="OS">{d.info.osVersion || '—'}</DataRow>
						{#if d.info.kernel}
							<!-- Only admins get the kernel. -->
							<DataRow label="Kernel">{d.info.kernel}</DataRow>
						{/if}
						<DataRow label="Model">{d.info.model || '—'}</DataRow>
						<DataRow label="Arch">{d.info.arch || '—'}</DataRow>
						<DataRow label="Cores">{d.info.cores || '—'}</DataRow>
						<DataRow label="Agent">{lanAgentState(d).label} · v{d.agent?.version}</DataRow>
						<DataRow label="Last report">{ago(m.at, now)} · {dateTime(m.at)}</DataRow>
					</dl>
				</Card>
			{/if}
			{#if d.ssh}
				<!-- Only admins get d.ssh. -->
				<SSHCard device={machine} {now} />
				{#if sshReady(d.ssh)}
					<EditorCard device={machine} {now} bind:editor />
					<DesktopCard device={machine} {now} bind:desktop />
				{/if}
			{/if}
			{#if d.settings.notes}
				<Card title="Your note">
					<p class="p-4 text-[13px] leading-5 whitespace-pre-wrap text-fg-muted">
						{d.settings.notes}
					</p>
				</Card>
			{/if}
		</div>
	</div>

	{#if m}
		<UsagePanel
			device={machine}
			bind:open={usageOpen}
			bind:metric={usageMetric}
			bind:at={usageAt}
			bind:range
		/>
	{/if}
	<LANSettingsDialog device={d} bind:open={editing} />
	<Dialog
		bind:open={revokeOpen}
		title="Revoke {d.name}'s agent?"
		description="Bield ignores its heartbeats and forgets what it reported. To add it again, run a new install command on the machine."
	>
		<p class="text-[13px] text-fg-muted">
			The agent keeps running until it's uninstalled, and tries again every few minutes.
		</p>
		{#snippet footer()}
			<Button variant="ghost" onclick={() => (revokeOpen = false)}>Cancel</Button>
			<Button variant="danger" loading={revoking} onclick={() => revoke(d.mac)}>Revoke</Button>
		{/snippet}
	</Dialog>
{:else if live.snapshot}
	<EmptyState title="No device here" icon={Network}>
		Firewalla doesn't list a device with this address now.
	</EmptyState>
{:else}
	<Skeleton class="h-64 rounded-lg" />
{/if}
