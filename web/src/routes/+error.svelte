<script lang="ts">
	import { page } from '$app/stores';
	import Header from '$lib/components/Header.svelte';
</script>

<svelte:head>
	<title>{$page.status} — Corpoethics</title>
</svelte:head>

<Header active="home" />

<main id="main-content" class="container err-main">
	<div class="card err-card">
		<div class="code">{$page.status}</div>
		<h1>
			{$page.status === 404 ? 'Page not found' : 'Something went wrong'}
		</h1>
		<p class="msg">{$page.error?.message || 'We could not load this page.'}</p>
		<div class="actions">
			<a href="/" class="btn btn-outline">Back to search</a>
			<a href="/quiz" class="btn btn-primary">Take the quiz</a>
		</div>
	</div>
</main>

<style>
	.err-main {
		padding-block: 64px;
		max-width: 560px;
	}

	.err-card {
		padding: 32px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.code {
		font-family: var(--font-display);
		font-size: 14px;
		font-weight: 700;
		color: var(--accent);
	}

	h1 {
		font-size: 32px;
	}

	.msg {
		color: var(--ink-muted);
		font-size: 15px;
	}

	.actions {
		display: flex;
		gap: 10px;
		margin-top: 8px;
	}
</style>
