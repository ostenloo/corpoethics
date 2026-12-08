<script lang="ts">
	import type { ActionData } from './$types';

	let { form }: { form: ActionData } = $props();
</script>

<svelte:head>
	<title>Admin sign in — Corpoethics</title>
</svelte:head>

<div class="login-shell">
	<main id="main-content" class="card login-card">
		<div class="top">
			<span class="brand">corpoethics admin</span>
			<span class="badge">Tailscale only</span>
		</div>
		<h1>Sign in to review queue</h1>
		<p class="sub">Enter the server’s <code>ADMIN_TOKEN</code>. It is stored in an HTTP-only cookie.</p>

		<form method="POST" action="?/login" class="form">
			<label for="admin-token">Admin token</label>
			<input id="admin-token" name="token" type="password" autocomplete="current-password" required />
			{#if form?.error}
				<div class="err" role="alert">{form.error}</div>
			{/if}
			<button type="submit" class="btn btn-primary btn-lg">Sign in</button>
		</form>
	</main>
</div>

<style>
	.login-shell {
		min-height: 100vh;
		background: var(--bg-subtle);
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 20px;
	}

	.login-card {
		width: 100%;
		max-width: 420px;
		padding: 28px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.top {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.brand {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 18px;
	}

	.badge {
		font-size: 11px;
		font-weight: 600;
		padding: 3px 8px;
		border-radius: 6px;
		background: var(--bg-subtle);
		color: var(--ink-muted);
	}

	h1 {
		font-size: 24px;
	}

	.sub {
		font-size: 14px;
		color: var(--ink-muted);
	}

	.form {
		display: flex;
		flex-direction: column;
		gap: 10px;
		margin-top: 4px;
	}

	label {
		font-size: 13px;
		font-weight: 600;
		color: var(--ink-muted);
	}

	input {
		height: 46px;
		padding: 0 12px;
		border-radius: 10px;
		border: 1px solid var(--border-strong);
		background: var(--surface);
		font-size: 15px;
	}

	.err {
		padding: 10px 12px;
		border-radius: 8px;
		background: var(--danger-soft);
		color: var(--danger-ink);
		font-size: 13px;
	}
</style>
