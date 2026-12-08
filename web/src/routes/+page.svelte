<script lang="ts">
	import Header from '$lib/components/Header.svelte';
	import { createBrowserApi } from '$lib/api/client';
	import { formatKind } from '$lib/format';
	import { page } from '$app/stores';

	interface SearchResult {
		entity_id: string;
		kind: string;
		name: string;
		country?: string | null;
		industry_code?: string | null;
		match_confidence: number;
		alias_type?: string;
	}

	let query = $state('');
	let results = $state<SearchResult[]>([]);
	let loading = $state(false);
	let searched = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	let deletedBanner = $derived($page.url.searchParams.get('deleted') === '1');

	function onInput() {
		const q = query.trim();
		if (timer) clearTimeout(timer);
		if (q.length < 2) {
			results = [];
			searched = false;
			loading = false;
			return;
		}
		loading = true;
		timer = setTimeout(async () => {
			try {
				const api = createBrowserApi();
				const { data } = await api.GET('/v1/search', {
					params: { query: { q, limit: 8 } }
				});
				results = (data?.results as SearchResult[] | undefined) ?? [];
				searched = true;
			} catch {
				results = [];
			} finally {
				loading = false;
			}
		}, 150);
	}
</script>

<svelte:head>
	<title>Corpoethics — Look up any brand</title>
	<meta
		name="description"
		content="Ownership chains and public enforcement records for the companies behind everyday products. Every incident links to its source."
	/>
</svelte:head>

<Header active="home" />

<main id="main-content" class="container home-main">
	{#if deletedBanner}
		<div class="deleted-notice" role="status">Your profile has been deleted.</div>
	{/if}

	<section class="hero">
		<h1>Look up any brand. See who owns it, and what they’ve done.</h1>
		<p class="hero-sub">
			Ownership chains and public enforcement records for the companies behind everyday products.
			Every incident links to its source.
		</p>
	</section>

	<section class="search-section" aria-label="Search">
		<form action="/search" method="GET" class="search-form">
			<label for="home-search" class="search-label">Search brands, products or companies</label>
			<div class="search-box" class:open={results.length > 0 || (searched && query.trim().length >= 2)}>
				<svg
					width="20"
					height="20"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					aria-hidden="true"
					class="search-icon"
				>
					<circle cx="11" cy="11" r="7" />
					<path d="M20 20l-3.5-3.5" />
				</svg>
				<input
					id="home-search"
					name="q"
					type="search"
					autocomplete="off"
					placeholder="Try a brand, product, or parent company…"
					bind:value={query}
					oninput={onInput}
					aria-autocomplete="list"
					aria-controls="home-search-results"
				/>
				<button type="submit" class="search-submit">Search</button>
			</div>

			{#if results.length > 0 || (searched && !loading && query.trim().length >= 2)}
				<div id="home-search-results" role="listbox" aria-label="Results" class="results-dropdown">
					{#if results.length === 0}
						<div class="empty-row">No matching brands or companies found for “{query.trim()}”.</div>
					{:else}
						{#each results as r (r.entity_id)}
							<a href="/e/{r.entity_id}" class="result-row" role="option" aria-selected="false">
								<span
									class="kind-badge"
									class:kind-company={r.kind === 'company'}
									class:kind-brand={r.kind !== 'company'}
								>
									{formatKind(r.kind)}
								</span>
								<span class="result-text">
									<span class="result-name">{r.name}</span>
									{#if r.country || r.industry_code}
										<span class="result-sub">
											{[r.country, r.industry_code ? `NAICS ${r.industry_code}` : null]
												.filter(Boolean)
												.join(' · ')}
										</span>
									{/if}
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
									class="row-arrow"
								>
									<path d="M9 6l6 6-6 6" />
								</svg>
							</a>
						{/each}
						<a href="/search?q={encodeURIComponent(query.trim())}" class="see-all-row">
							See all results for “{query.trim()}” →
						</a>
					{/if}
				</div>
			{/if}
		</form>
	</section>

	<section class="cta-banner">
		<div class="cta-copy">
			<h2>How do your everyday brands stack up?</h2>
			<p>Pick the issues you care about and the brands you use. Five minutes, no account.</p>
		</div>
		<a href="/quiz" class="cta-btn">Take the quiz</a>
	</section>
</main>

<style>
	.home-main {
		padding-top: 56px;
		padding-bottom: 72px;
		display: flex;
		flex-direction: column;
		gap: 44px;
	}

	@media (min-width: 768px) {
		.home-main {
			padding-top: 72px;
			gap: 48px;
		}
	}

	.deleted-notice {
		max-width: var(--max-w-narrow);
		padding: 12px 16px;
		border-radius: 12px;
		background: var(--accent-soft);
		color: var(--accent-ink);
		font-size: 14px;
		font-weight: 500;
	}

	.hero {
		max-width: var(--max-w-narrow);
		display: flex;
		flex-direction: column;
		gap: 18px;
	}

	.hero h1 {
		font-weight: 700;
		font-size: clamp(34px, 6vw, 56px);
		line-height: 1.03;
		letter-spacing: -1.4px;
	}

	.hero-sub {
		font-size: 18px;
		line-height: 1.5;
		color: var(--ink-secondary);
	}

	.search-section {
		max-width: var(--max-w-narrow);
	}

	.search-form {
		display: flex;
		flex-direction: column;
	}

	.search-label {
		font-size: 13px;
		font-weight: 600;
		color: var(--ink-muted);
		margin-bottom: 8px;
	}

	.search-box {
		height: 60px;
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 0 8px 0 16px;
		background: var(--surface);
		border: 1.5px solid var(--accent);
		border-radius: 14px;
	}

	.search-box.open {
		border-radius: 14px 14px 0 0;
	}

	.search-icon {
		color: var(--ink-muted);
		flex: none;
	}

	.search-box input {
		flex: 1;
		min-width: 0;
		border: none;
		outline: none;
		box-shadow: none;
		font-size: 17px;
		background: transparent;
		color: var(--ink);
	}

	.search-submit {
		height: 44px;
		padding: 0 16px;
		border: none;
		border-radius: 10px;
		background: var(--accent);
		color: #ffffff;
		font-size: 14px;
		font-weight: 600;
	}

	.search-submit:hover {
		background: var(--accent-hover);
	}

	.results-dropdown {
		background: var(--surface);
		border: 1.5px solid var(--accent);
		border-top: 1px solid var(--border);
		border-radius: 0 0 14px 14px;
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}

	.result-row {
		min-height: 60px;
		padding: 10px 16px;
		display: flex;
		align-items: center;
		gap: 12px;
		text-decoration: none;
		color: var(--ink);
		border-bottom: 1px solid var(--divider);
	}

	.result-row:hover {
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

	.result-text {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.result-name {
		font-size: 16px;
		font-weight: 600;
	}

	.result-sub {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.row-arrow {
		color: var(--ink-faint);
		flex: none;
	}

	.empty-row,
	.see-all-row {
		padding: 14px 16px;
		font-size: 14px;
		color: var(--ink-muted);
		text-decoration: none;
	}

	.see-all-row {
		color: var(--accent);
		font-weight: 600;
	}

	.cta-banner {
		background: var(--invert-bg);
		color: var(--invert-fg);
		border-radius: var(--radius-xl);
		padding: 28px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 20px;
	}

	@media (min-width: 640px) {
		.cta-banner {
			padding: 32px;
		}
	}

	.cta-copy {
		flex: 1 1 400px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.cta-copy h2 {
		font-size: 28px;
		letter-spacing: -0.5px;
		color: var(--invert-fg);
	}

	.cta-copy p {
		font-size: 16px;
		color: var(--invert-muted);
	}

	.cta-btn {
		height: 52px;
		padding: 0 24px;
		border-radius: 12px;
		background: var(--invert-fg);
		color: var(--invert-bg);
		font-weight: 600;
		font-size: 16px;
		display: inline-flex;
		align-items: center;
		text-decoration: none;
	}

	.cta-btn:hover {
		opacity: 0.92;
		color: var(--invert-bg);
	}
</style>
