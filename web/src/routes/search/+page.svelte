<script lang="ts">
	import Header from '$lib/components/Header.svelte';
	import { formatKind } from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const kinds = [
		{ value: '', label: 'All' },
		{ value: 'brand', label: 'Brands' },
		{ value: 'company', label: 'Companies' },
		{ value: 'product', label: 'Products' }
	];
</script>

<svelte:head>
	<title>{data.q ? `Search: ${data.q} — Corpoethics` : 'Search — Corpoethics'}</title>
</svelte:head>

<Header active="home" />

<main id="main-content" class="container search-page">
	<h1>Search brands, products and companies</h1>

	<form method="GET" action="/search" class="search-controls">
		<div class="input-row">
			<label for="search-q" class="sr-only">Search query</label>
			<input
				id="search-q"
				name="q"
				type="search"
				value={data.q}
				placeholder="e.g. Nestle, Coca-Cola, Boeing, Patagonia"
				required
			/>
			<button type="submit" class="btn btn-primary">Search</button>
		</div>
		<div class="kind-filters" role="group" aria-label="Filter by kind">
			{#each kinds as k (k.value)}
				<button
					type="submit"
					name="kind"
					value={k.value}
					class="pill-btn"
					class:active={data.kind === k.value}
				>
					{k.label}
				</button>
			{/each}
		</div>
	</form>

	{#if data.error}
		<div class="err-box" role="alert">{data.error}</div>
	{:else if data.q}
		<p class="count-line">
			{data.results.length}
			{data.results.length === 1 ? 'result' : 'results'} for <strong>“{data.q}”</strong>
		</p>

		{#if data.results.length === 0}
			<div class="card empty-card">
				<p>No matching entities found. Try a shorter brand or parent company name.</p>
			</div>
		{:else}
			<div class="card results-list">
				{#each data.results as r (r.entity_id)}
					<a href="/e/{r.entity_id}" class="result-item">
						<span
							class="kind-badge"
							class:kind-company={r.kind === 'company'}
							class:kind-brand={r.kind !== 'company'}
						>
							{formatKind(r.kind)}
						</span>
						<span class="meta">
							<span class="name">{r.name}</span>
							<span class="sub">
								{[
									r.country,
									r.industry_code ? `NAICS ${r.industry_code}` : null,
									`match ${Math.round((r.match_confidence ?? 0) * 100)}%`
								]
									.filter(Boolean)
									.join(' · ')}
							</span>
						</span>
						<svg
							width="16"
							height="16"
							viewBox="0 0 24 24"
							fill="none"
							stroke="currentColor"
							stroke-width="2"
							stroke-linecap="round"
							aria-hidden="true"
							class="arrow"
						>
							<path d="M9 6l6 6-6 6" />
						</svg>
					</a>
				{/each}
			</div>
		{/if}
	{/if}
</main>

<style>
	.search-page {
		max-width: var(--max-w-narrow);
		padding-top: 40px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 20px;
	}

	h1 {
		font-size: clamp(28px, 4vw, 38px);
		letter-spacing: -0.8px;
	}

	.search-controls {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.input-row {
		display: flex;
		gap: 8px;
	}

	.input-row input {
		flex: 1;
		min-width: 0;
		height: 48px;
		padding: 0 14px;
		border-radius: 12px;
		border: 1.5px solid var(--accent);
		background: var(--surface);
		font-size: 16px;
	}

	.kind-filters {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.pill-btn {
		height: 36px;
		padding: 0 14px;
		border-radius: var(--radius-pill);
		border: 1px solid var(--border-strong);
		background: var(--surface);
		font-size: 13px;
		font-weight: 500;
	}

	.pill-btn.active {
		background: var(--invert-bg);
		border-color: var(--invert-bg);
		color: var(--invert-fg);
	}

	.count-line {
		font-size: 14px;
		color: var(--ink-muted);
	}

	.err-box {
		padding: 12px 16px;
		border-radius: 12px;
		background: var(--danger-soft);
		color: var(--danger-ink);
		font-size: 14px;
	}

	.empty-card {
		padding: 24px;
		color: var(--ink-muted);
	}

	.results-list {
		overflow: hidden;
	}

	.result-item {
		min-height: 62px;
		padding: 12px 16px;
		display: flex;
		align-items: center;
		gap: 12px;
		text-decoration: none;
		color: var(--ink);
		border-bottom: 1px solid var(--divider);
	}

	.result-item:last-child {
		border-bottom: none;
	}

	.result-item:hover {
		background: var(--accent-tint);
	}

	.kind-badge {
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.4px;
		text-transform: uppercase;
		padding: 3px 8px;
		border-radius: 6px;
		flex: none;
	}

	.kind-company {
		background: var(--invert-bg);
		color: var(--invert-fg);
	}

	.kind-brand {
		background: var(--accent-soft);
		color: var(--accent-ink);
	}

	.meta {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.name {
		font-size: 16px;
		font-weight: 600;
	}

	.sub {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.arrow {
		color: var(--ink-faint);
	}
</style>
