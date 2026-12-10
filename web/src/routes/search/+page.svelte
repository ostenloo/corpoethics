<script lang="ts">
	import { goto } from '$app/navigation';
	import { formatKind } from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	let q = $state('');
	let kind = $state('');

	$effect(() => {
		q = data.q || '';
		kind = data.kind || '';
	});

	function runSearch(e?: SubmitEvent) {
		e?.preventDefault();
		const params = new URLSearchParams();
		if (q.trim()) params.set('q', q.trim());
		if (kind) params.set('kind', kind);
		goto(`/search?${params.toString()}`);
	}

	const kinds = [
		{ id: '', label: 'All' },
		{ id: 'brand', label: 'Brands' },
		{ id: 'company', label: 'Companies' },
		{ id: 'product', label: 'Products' }
	];
</script>

<svelte:head>
	<title>{data.q ? `Search: ${data.q}` : 'Search'} · corpoethics</title>
</svelte:head>

<main class="wrap search-main">
	<h1 class="display search-h1">Search brands and companies</h1>

	<form onsubmit={runSearch} class="search-form">
		<input
			type="search"
			bind:value={q}
			placeholder="Search a brand, product, or company…"
			aria-label="Search query"
			class="search-input"
		/>
		<button type="submit" class="btn btn-primary">Search</button>
	</form>

	<div class="kind-row">
		{#each kinds as k (k.id)}
			<button
				type="button"
				class="kind-btn"
				class:active={kind === k.id}
				onclick={() => {
					kind = k.id;
					runSearch();
				}}
			>
				{k.label}
			</button>
		{/each}
	</div>

	{#if data.error}
		<div class="card err-box">{data.error}</div>
	{:else if data.q && data.results.length === 0}
		<div class="card empty-box">
			No matches for “{data.q}”. Try a parent company name or fewer words.
		</div>
	{:else if data.results.length > 0}
		<div class="card-shadow results-list">
			{#each data.results as r (r.entity_id)}
				<a href="/e/{r.slug || r.entity_id}" class="res-row">
					<span class="chip {r.kind === 'brand' || r.kind === 'product' ? 'chip-olive' : 'chip-ink'}">
						{formatKind(r.kind)}
					</span>
					<span class="res-info">
						<span class="res-name">{r.name}</span>
						{#if r.country}
							<span class="res-sub">{r.country}</span>
						{/if}
					</span>
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#8C735A" stroke-width="2" stroke-linecap="round" aria-hidden="true">
						<path d="M9 6l6 6-6 6" />
					</svg>
				</a>
			{/each}
		</div>
	{/if}
</main>

<style>
	.search-main {
		padding-top: 40px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 20px;
		max-width: 820px;
	}

	.search-h1 {
		font-size: clamp(30px, 4vw, 40px);
	}

	.search-form {
		display: flex;
		gap: 10px;
	}

	.search-input {
		flex: 1;
		min-width: 0;
		height: 52px;
		padding: 0 16px;
		border-radius: 14px;
		border: 2px solid var(--ink);
		background: var(--card);
		font-size: 16px;
	}

	.kind-row {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.kind-btn {
		height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		background: var(--card);
		font-size: 14px;
		font-weight: 600;
	}

	.kind-btn.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.results-list {
		overflow: hidden;
		display: flex;
		flex-direction: column;
	}

	.res-row {
		min-height: 60px;
		padding: 12px 18px;
		display: flex;
		align-items: center;
		gap: 14px;
		text-decoration: none;
		border-top: 1px solid var(--line-soft);
	}

	.res-row:first-child {
		border-top: none;
	}

	.res-row:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.res-info {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.res-name {
		font-size: 16px;
		font-weight: 600;
	}

	.res-sub {
		font-size: 13px;
		color: var(--muted);
	}

	.err-box,
	.empty-box {
		padding: 20px;
		color: var(--ink-2);
	}
</style>
