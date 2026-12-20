<!--
	Where admins change a local network device's display name, whether it
	raises an alert when Firewalla stops seeing it, and its notes.
-->
<script lang="ts">
	import { untrack } from 'svelte';
	import { putLANSettings } from '#lib/api/client.js';
	import type { LANDevice, LANSettings } from '#lib/api/types.js';
	import { plural } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Field from '#lib/ui/Field.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Switch from '#lib/ui/Switch.svelte';
	import Textarea from '#lib/ui/Textarea.svelte';

	interface Props {
		device: LANDevice;
		open?: boolean;
	}

	let { device, open = $bindable(false) }: Props = $props();

	const id = $props.id();

	// The form starts from the device's settings each time the dialog opens,
	// and stays put while it's open, even as new snapshots come.
	let opened: LANSettings | null = null;
	const settings = $derived.by(() => {
		if (open) {
			opened = { ...untrack(() => device.settings) };
		}
		return opened;
	});
	let name = $derived(settings?.displayName ?? '');
	let alertOffline = $derived(settings?.alertOffline ?? false);
	let notes = $derived(settings?.notes ?? '');
	let saving = $state(false);

	const offlineMinutes = $derived(live.snapshot?.hub.thresholds.offlineMinutes);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		try {
			await putLANSettings(device.mac, { displayName: name.trim(), alertOffline, notes });
			open = false;
		} catch {
			// putLANSettings showed the error.
		} finally {
			saving = false;
		}
	}
</script>

<Dialog
	bind:open
	title="Device settings"
	description="{device.firewallaName || device.mac} · {device.mac}"
>
	<form id="{id}-form" class="space-y-4" onsubmit={save} novalidate>
		<Field label="Display name" hint="Leave it empty to use the name Firewalla shows.">
			<Input bind:value={name} placeholder={device.firewallaName || device.name} maxlength={64} />
		</Field>
		{#if device.deviceId}
			<p class="rounded-lg border border-line bg-canvas px-3 py-2.5 text-[12px] text-fg-subtle">
				It's on the tailnet too, so its device page has its offline alert.
			</p>
		{:else}
			<div
				class="flex items-center justify-between gap-4 rounded-lg border border-line bg-canvas px-3 py-2.5"
			>
				<label for="{id}-alert">
					<span class="block text-[13px] font-medium text-fg">Alert when offline</span>
					<span class="block text-[12px] text-fg-subtle">
						{#if offlineMinutes}
							Bield raises an alert once Firewalla hasn't seen it for {plural(
								offlineMinutes,
								'minute'
							)}.
						{:else}
							Bield raises an alert once Firewalla hasn't seen it for a while.
						{/if}
						Off by default, since phones and TVs come and go.
					</span>
				</label>
				<Switch id="{id}-alert" bind:checked={alertOffline} />
			</div>
		{/if}
		<Field label="Notes" hint="Viewers can read these too.">
			<Textarea bind:value={notes} placeholder="Where it is, what it's for…" maxlength={4000} />
		</Field>
	</form>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (open = false)}>Cancel</Button>
		<Button variant="primary" type="submit" form="{id}-form" loading={saving}>Save</Button>
	{/snippet}
</Dialog>
