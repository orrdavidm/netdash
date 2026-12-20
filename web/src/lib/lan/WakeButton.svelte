<!--
	Sends a Wake-on-LAN packet to a device on the local network. Only admins
	see it, and it's only worth showing while the device is offline.
-->
<script lang="ts">
	import Power from '@lucide/svelte/icons/power';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import { wakeLAN } from '#lib/api/client.js';
	import Button from '#lib/ui/Button.svelte';
	import type { ButtonSize, ButtonVariant } from '#lib/ui/button.js';

	interface Props {
		mac: string;
		name: string;
		size?: ButtonSize;
		variant?: ButtonVariant;
	}

	let { mac, name, size = 'xs', variant = 'ghost' }: Props = $props();
	let busy = $state(false);

	async function wake() {
		busy = true;
		try {
			await wakeLAN(mac, name);
		} catch {
			// wakeLAN showed the error.
		} finally {
			busy = false;
		}
	}
</script>

<AdminOnly>
	<Button
		{size}
		{variant}
		loading={busy}
		onclick={wake}
		title="Send a Wake-on-LAN packet. Its network card has to be set up for it."
	>
		<Power class="size-3.5" /> Wake
	</Button>
</AdminOnly>
