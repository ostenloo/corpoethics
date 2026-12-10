<script lang="ts">
	import { page } from '$app/stores';
</script>

<svelte:head>
	<title>{$page.status} · corpoethics</title>
</svelte:head>

<main class="wrap err-wrap">
	<div class="card-shadow err-card">
		<span class="eyebrow">Error {$page.status}</span>
		<h1 class="display err-title">
			{$page.status === 404 ? 'Page not found' : 'Something went wrong'}
		</h1>
		<p class="err-body">
			{$page.error?.message || 'We could not load what you asked for.'}
		</p>
		<div class="err-actions">
			<a href="/" class="btn btn-primary">Go home</a>
			<a href="/quiz" class="btn btn-secondary">Take the quiz</a>
		</div>
	</div>
</main>

<style>
	.err-wrap {
		padding: 64px 24px 80px;
		display: flex;
		justify-content: center;
	}

	.err-card {
		max-width: 560px;
		width: 100%;
		padding: 36px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.err-title {
		font-size: 36px;
		line-height: 1.1;
	}

	.err-body {
		font-size: 16px;
		color: var(--ink-2);
	}

	.err-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 12px;
		margin-top: 8px;
	}
</style>
