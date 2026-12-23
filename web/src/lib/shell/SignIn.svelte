<!--
	What someone on the home network sees until they sign in. On the tailnet,
	Tailscale says who they are, so there's nothing to sign in to.
-->
<script lang="ts">
	import { ApiError, signIn } from '#lib/api/client.js';
	import Button from '#lib/ui/Button.svelte';
	import Field from '#lib/ui/Field.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Logo from './Logo.svelte';

	let login = $state('');
	let password = $state('');
	let error = $state('');
	let busy = $state(false);

	async function submit(event: SubmitEvent) {
		event.preventDefault();
		busy = true;
		error = '';
		try {
			await signIn(login, password);
			location.reload();
		} catch (err) {
			error = err instanceof ApiError ? err.message : "Can't reach the hub.";
			password = '';
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>Sign in · Bield</title>
</svelte:head>

<main class="grid min-h-dvh place-items-center p-6">
	<section class="w-full max-w-sm card p-6">
		<div class="flex items-center gap-2.5">
			<span
				class="flex size-7 items-center justify-center rounded-md border border-line-strong bg-raised text-fg"
			>
				<Logo class="size-4" />
			</span>
			<h1 class="text-[16px] font-semibold tracking-[-0.01em]">Sign in to Bield</h1>
		</div>
		<form class="mt-5 grid gap-4" onsubmit={submit}>
			<Field label="Login">
				<Input
					bind:value={login}
					type="text"
					name="username"
					autocomplete="username"
					autocapitalize="none"
					spellcheck="false"
					placeholder="you@example.com"
					required
				/>
			</Field>
			<Field label="Password">
				<Input
					bind:value={password}
					type="password"
					name="password"
					autocomplete="current-password"
					required
				/>
			</Field>
			{#if error}
				<p class="text-[13px] text-red-fg" role="alert">{error}</p>
			{/if}
			<Button type="submit" variant="primary" loading={busy}>Sign in</Button>
		</form>
		<p class="mt-4 text-[13px] text-fg-subtle">
			An admin sets passwords on the machine Bield runs on, with
			<code class="font-mono text-[12px]">bield admin set-password</code>.
		</p>
	</section>
</main>
