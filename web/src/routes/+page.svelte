<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/stores';
	import { createBrowserApi } from '$lib/api/client';
	import { subscribeSavedReports, type SavedReport } from '$lib/reports';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	interface SearchHit {
		entity_id: string;
		slug?: string;
		name: string;
		kind: string;
		country?: string | null;
	}

	let query = $state('');
	let hits = $state<SearchHit[]>([]);
	let dropdownOpen = $state(false);
	let searchTimer: ReturnType<typeof setTimeout> | null = null;
	let isMobile = $state(false);

	// Featured chains carousel state
	const chains = $derived(data.featuredChains ?? []);
	let activeIdx = $state(0);
	let paused = $state(false);
	let manualAnnouncement = $state('');
	let reducedMotion = $state(false);

	// Device-saved reports strip
	let savedReports = $state<SavedReport[]>([]);
	let reportsTrack = $state<HTMLDivElement | null>(null);
	let canScrollLeft = $state(false);
	let canScrollRight = $state(false);
	const hasReportOverflow = $derived(savedReports.length > 3);

	const deletedNotice = $derived($page.url.searchParams.get('deleted') === '1');

	const activeSources = $derived.by(() => {
		const pretty: Record<string, string> = {
			osha: 'OSHA',
			echo: 'EPA ECHO',
			openfda: 'openFDA',
			cpsc: 'CPSC',
			nhtsa: 'NHTSA',
			whd: 'Dept. of Labor',
			fec: 'FEC',
			sec: 'SEC',
			wikidata: 'Wikidata',
			off: 'Open Food Facts',
			cpr: 'Prosecution Registry',
			rollcall: 'Congress votes',
			gleif: 'GLEIF',
			lda: 'Senate LDA',
			nlrb: 'NLRB',
			ghgrp: 'EPA GHGRP',
			hhsocr: 'HHS OCR',
			opensanctions: 'OpenSanctions'
		};
		const ok = (data.sources ?? []).filter((s) => s.last_success_at && !s.stale);
		const list = ok.length > 0 ? ok : (data.sources ?? []).filter((s) => s.enabled !== false);
		return list.slice(0, 10).map((s) => pretty[s.name] || s.name.toUpperCase());
	});

	const tryBrands = $derived.by(() => {
		if (chains.length > 0) {
			return chains.slice(0, 4).map((c) => ({ label: c.brand_name, id: c.brand_slug || c.brand_id }));
		}
		return [
			{ label: 'Walmart', id: null },
			{ label: 'Amazon', id: null },
			{ label: 'Apple', id: null },
			{ label: 'Coca-Cola', id: null }
		];
	});

	function updateReportScroll() {
		if (!reportsTrack) {
			canScrollLeft = false;
			canScrollRight = false;
			return;
		}
		const maxScroll = reportsTrack.scrollWidth - reportsTrack.clientWidth;
		canScrollLeft = reportsTrack.scrollLeft > 4;
		canScrollRight = maxScroll - reportsTrack.scrollLeft > 4;
	}

	function scrollReports(dir: -1 | 1) {
		if (!reportsTrack) return;
		const firstCard = reportsTrack.querySelector<HTMLElement>('.saved-card');
		const step = firstCard ? firstCard.getBoundingClientRect().width + 16 : reportsTrack.clientWidth * 0.85;
		reportsTrack.scrollBy({
			left: dir * step,
			behavior: reducedMotion ? 'auto' : 'smooth'
		});
	}

	$effect(() => {
		const _count = savedReports.length;
		const _track = reportsTrack;
		if (!_track || _count <= 3) {
			canScrollLeft = false;
			canScrollRight = false;
			return;
		}
		const raf = requestAnimationFrame(updateReportScroll);
		return () => cancelAnimationFrame(raf);
	});

	onMount(() => {
		const unsub = subscribeSavedReports((list) => {
			savedReports = list;
		});

		const onResize = () => updateReportScroll();
		window.addEventListener('resize', onResize);

		const mql = window.matchMedia('(max-width: 899px)');
		isMobile = mql.matches;
		const onMql = (e: MediaQueryListEvent) => (isMobile = e.matches);
		mql.addEventListener('change', onMql);

		reducedMotion =
			typeof window !== 'undefined' &&
			window.matchMedia &&
			window.matchMedia('(prefers-reduced-motion: reduce)').matches;

		let timer: ReturnType<typeof setInterval> | null = null;
		if (!reducedMotion && chains.length > 1) {
			timer = setInterval(() => {
				if (paused || document.hidden) return;
				activeIdx = (activeIdx + 1) % chains.length;
			}, 6600);
		}

		return () => {
			unsub();
			window.removeEventListener('resize', onResize);
			mql.removeEventListener('change', onMql);
			if (timer) clearInterval(timer);
		};
	});

	function goSlide(nextIdx: number) {
		if (chains.length === 0) return;
		const wrapped = (nextIdx + chains.length) % chains.length;
		activeIdx = wrapped;
		const c = chains[wrapped];
		manualAnnouncement = `Showing ${wrapped + 1} of ${chains.length}: ${c.brand_name}, owned by ${c.parent_name}.`;
	}

	function onSearchInput() {
		if (searchTimer) clearTimeout(searchTimer);
		const q = query.trim();
		if (q.length < 2) {
			hits = [];
			dropdownOpen = false;
			return;
		}
		searchTimer = setTimeout(async () => {
			try {
				const api = createBrowserApi();
				const res = await api.GET('/v1/search', {
					params: { query: { q, limit: 5 } }
				});
				hits = (res.data?.results ?? []).map((r) => ({
					entity_id: r.entity_id,
					slug: r.slug,
					name: r.name,
					kind: r.kind,
					country: r.country
				}));
				dropdownOpen = hits.length > 0;
			} catch {
				hits = [];
				dropdownOpen = false;
			}
		}, 160);
	}

	function submitSearch(e: SubmitEvent) {
		e.preventDefault();
		const q = query.trim();
		if (!q) return;
		dropdownOpen = false;
		goto(`/search?q=${encodeURIComponent(q)}`);
	}

	function rungDotColor(index: number, total: number): string {
		if (index === 0) return '#E0A526';
		if (index === total - 1) return '#B04E17';
		return '#D2691E';
	}

	function rungRole(index: number, total: number): string {
		if (index === 0) return 'The brand you buy';
		if (index === total - 1) return 'Ultimate parent';
		return 'Subsidiary';
	}

	function relationWord(rel?: string): string {
		if (rel === 'brand_of' || rel === 'product_of') return 'made by';
		return 'owned by';
	}

	const steps = [
		{
			n: '1',
			color: '#E0A526',
			title: 'Search a brand',
			body: 'Type anything on your shelf or in your wallet: a coffee, a phone, a bank.'
		},
		{
			n: '2',
			color: '#D2691E',
			title: 'See who owns it',
			body: 'Follow the chain from brand to subsidiary to the parent company at the top.'
		},
		{
			n: '3',
			color: '#B04E17',
			title: 'Check the record',
			body: 'Read that company’s enforcement cases, with a link to every source.'
		}
	];
</script>

<svelte:head>
	<title>corpoethics — Know who’s behind the brands you buy</title>
</svelte:head>

<main class="wrap home-main">
	{#if deletedNotice}
		<div class="deleted-banner" role="status">
			Your report has been permanently deleted.
		</div>
	{/if}

	<!-- Hero -->
	<section class="hero" class:single-col={chains.length === 0}>
		<div class="hero-left">
			<div class="eyebrow">Free · No account · Public records</div>
			<h1 class="display hero-h1">Know who’s behind the brands you buy.</h1>
			<p class="hero-lead">
				Look up any brand to see the company that really owns it, and what that company has done.
				Every incident links to its source.
			</p>

			<div class="search-wrap">
				<label for="home-search" class="search-label">Search brands, products or companies</label>
				<form
					onsubmit={submitSearch}
					class="search-bar"
					class:open={dropdownOpen && hits.length > 0}
				>
					<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="#3B2A1E" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
						<circle cx="11" cy="11" r="7" />
						<path d="M20 20l-3.5-3.5" />
					</svg>
					<input
						id="home-search"
						type="search"
						bind:value={query}
						oninput={onSearchInput}
						onfocus={() => {
							if (hits.length > 0) dropdownOpen = true;
						}}
						placeholder={isMobile ? 'A brand or company' : 'Search a brand or company…'}
						autocomplete="off"
					/>
					<button type="submit" class="search-submit">Search</button>
				</form>

				{#if dropdownOpen && hits.length > 0}
					<div role="listbox" aria-label="Search suggestions" class="search-dropdown">
						{#each hits as h (h.entity_id)}
							<a
								href="/e/{h.slug || h.entity_id}"
								role="option"
								aria-selected="false"
								class="drop-row"
								onclick={() => (dropdownOpen = false)}
							>
								<span class="kind-pill" class:brand={h.kind === 'brand' || h.kind === 'product'}>
									{h.kind}
								</span>
								<span class="drop-text">
									<span class="drop-name">{h.name}</span>
									{#if h.country}
										<span class="drop-sub">{h.country}</span>
									{/if}
								</span>
								<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#8C735A" stroke-width="2" stroke-linecap="round" aria-hidden="true">
									<path d="M9 6l6 6-6 6" />
								</svg>
							</a>
						{/each}
					</div>
				{/if}
			</div>

			<div class="try-row">
				<span class="try-label">Try:</span>
				{#each tryBrands as t (t.label)}
					{#if t.id}
						<a href="/e/{t.id}" class="try-pill"><span class="try-pill-face">{t.label}</span></a>
					{:else}
						<a href="/search?q={encodeURIComponent(t.label)}" class="try-pill"><span class="try-pill-face">{t.label}</span></a>
					{/if}
				{/each}
			</div>
		</div>

		{#if chains.length > 0}
			<figure
				aria-label="Example ownership chains"
				aria-roledescription="carousel"
				class="card-ink-shadow hero-carousel"
				onmouseenter={() => (paused = true)}
				onmouseleave={() => (paused = false)}
				onfocusin={() => (paused = true)}
				onfocusout={() => (paused = false)}
			>
				<div class="sunset-stripe" aria-hidden="true"></div>
				<div class="carousel-body">
					<div class="carousel-head">
						<span class="eyebrow-muted">Who really owns it?</span>
						<span class="carousel-status">
							{paused ? 'Paused' : `${activeIdx + 1} of ${chains.length}`}
						</span>
					</div>

					<div class="sr-only" aria-live="polite">{manualAnnouncement}</div>

					<div class="slides-stage">
						{#each chains as ch, slideIdx (ch.brand_id)}
							{@const isActive = slideIdx === activeIdx}
							<div
								role="group"
								aria-roledescription="slide"
								aria-label="{slideIdx + 1} of {chains.length}: {ch.brand_name}"
								aria-hidden={!isActive}
								class="slide-body"
								class:inactive={!isActive}
							>
								{#each ch.chain as rung, j (rung.entity_id + '-' + j)}
									<div
										class="rung-wrap"
										class:ce-in={isActive}
										style="animation-delay: {j * 150}ms"
									>
										<a
											href="/e/{rung.slug || rung.entity_id}"
											tabindex={isActive ? undefined : -1}
											class="rung-card"
											class:ultimate={j === ch.chain.length - 1}
										>
											<span
												class="display rung-dot"
												style="background: {rungDotColor(j, ch.chain.length)}"
											>
												{rung.name.charAt(0).toUpperCase()}
											</span>
											<span class="rung-text">
												<span class="rung-role">{rung.role || rungRole(j, ch.chain.length)}</span>
												<span class="rung-name">{rung.name}</span>
											</span>
										</a>
										{#if j < ch.chain.length - 1}
											<div class="rung-link">
												<svg width="14" height="22" viewBox="0 0 14 22" fill="none" stroke="#3B2A1E" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
													<path d="M7 1v19M2 15l5 5 5-5" />
												</svg>
												<span>{rung.link || relationWord()}</span>
											</div>
										{/if}
									</div>
								{/each}

								<div
									class="slide-foot"
									class:ce-in={isActive}
									style="animation-delay: {ch.chain.length * 150}ms"
								>
									<span class="slide-note">
										<strong>{ch.incident_count} enforcement {ch.incident_count === 1 ? 'case' : 'cases'}</strong>
										on {ch.parent_name}
									</span>
									<a
										href="/e/{ch.parent_slug || ch.parent_id}"
										tabindex={isActive ? undefined : -1}
										class="record-link"
									>
										See record →
									</a>
								</div>
							</div>
						{/each}
					</div>

					{#if chains.length > 1}
						<div class="carousel-controls">
							<button
								type="button"
								class="ctrl-btn"
								aria-label="Previous company"
								onclick={() => goSlide(activeIdx - 1)}
							>
								<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M15 18l-6-6 6-6" />
								</svg>
							</button>

							<div class="dot-strip">
								{#each chains as c, k (c.brand_id)}
									<button
										type="button"
										class="dot-hit"
										aria-label="Show {c.brand_name}"
										aria-current={k === activeIdx ? 'true' : undefined}
										onclick={() => goSlide(k)}
									>
										<span class="dot-pill" class:active={k === activeIdx}></span>
									</button>
								{/each}
							</div>

							<button
								type="button"
								class="ctrl-btn"
								aria-label="Next company"
								onclick={() => goSlide(activeIdx + 1)}
							>
								<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M9 18l6-6-6-6" />
								</svg>
							</button>
						</div>
					{/if}
				</div>
			</figure>
		{/if}
	</section>

	<!-- Your reports strip (shown only when reports exist on this device) -->
	{#if savedReports.length > 0}
		<section aria-labelledby="saved-reports-heading" class="saved-sec">
			<div class="saved-head">
				<div class="saved-head-copy">
					<h2 id="saved-reports-heading" class="display sec-h2">Your reports</h2>
					<span class="saved-sub">
						{#if hasReportOverflow}
							{savedReports.length} saved on this device
						{:else}
							Saved on this device
						{/if}
					</span>
				</div>
				{#if hasReportOverflow}
					<div class="saved-nav" aria-label="Scroll saved reports">
						<button
							type="button"
							class="saved-nav-btn"
							aria-label="Previous saved reports"
							disabled={!canScrollLeft}
							onclick={() => scrollReports(-1)}
						>
							<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
								<path d="M15 18l-6-6 6-6" />
							</svg>
						</button>
						<button
							type="button"
							class="saved-nav-btn"
							aria-label="Next saved reports"
							disabled={!canScrollRight}
							onclick={() => scrollReports(1)}
						>
							<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
								<path d="M9 18l6-6-6-6" />
							</svg>
						</button>
					</div>
				{/if}
			</div>
			{#if hasReportOverflow}
				<div
					bind:this={reportsTrack}
					class="saved-rail"
					role="region"
					aria-label="Saved reports carousel"
					onscroll={updateReportScroll}
				>
					{#each savedReports as r (r.id)}
						<a href="/r/{r.id}" class="card-shadow saved-card saved-card-rail">
							<span class="saved-label">{r.label}</span>
							<span class="saved-meta">
								{r.mode === 'both' ? 'Values + Politics' : r.mode === 'politics' ? 'Politics' : 'Values'} · Open report →
							</span>
						</a>
					{/each}
				</div>
			{:else}
				<div class="saved-grid">
					{#each savedReports as r (r.id)}
						<a href="/r/{r.id}" class="card-shadow saved-card">
							<span class="saved-label">{r.label}</span>
							<span class="saved-meta">
								{r.mode === 'both' ? 'Values + Politics' : r.mode === 'politics' ? 'Politics' : 'Values'} · Open report →
							</span>
						</a>
					{/each}
				</div>
			{/if}
		</section>
	{/if}

	<!-- How it works -->
	<section aria-labelledby="how-heading" class="how-sec">
		<h2 id="how-heading" class="display sec-h2">How it works</h2>
		<div class="how-grid">
			{#each steps as s (s.n)}
				<div class="card how-card">
					<span class="display how-num" style="background: {s.color}">{s.n}</span>
					<h3>{s.title}</h3>
					<p>{s.body}</p>
				</div>
			{/each}
		</div>
	</section>

	<!-- Built on public records -->
	<section aria-labelledby="data-heading" class="records-strip">
		<div class="records-copy">
			<h2 id="data-heading">Built on public records</h2>
			<span>Federal enforcement data and open databases.</span>
		</div>
		<div class="records-pills">
			{#each activeSources as name (name)}
				<span class="rec-pill">{name}</span>
			{/each}
			<a href="/sources" class="all-sources-link">All sources →</a>
		</div>
	</section>

	<!-- Quiz banner -->
	<section class="card-ink-shadow quiz-banner">
		<svg width="320" height="160" viewBox="0 0 320 160" aria-hidden="true" class="banner-sun">
			<defs>
				<clipPath id="cta-sun">
					<circle cx="160" cy="160" r="150" />
				</clipPath>
			</defs>
			<circle cx="160" cy="160" r="150" fill="#E0A526" />
			<g clip-path="url(#cta-sun)">
				<rect x="0" y="60" width="320" height="18" fill="#D2691E" />
				<rect x="0" y="92" width="320" height="18" fill="#B04E17" />
				<rect x="0" y="124" width="320" height="40" fill="#3B2A1E" />
			</g>
		</svg>
		<div class="banner-copy">
			<h2 class="display banner-h2">How do your everyday brands stack up?</h2>
			<p>
				Answer a few questions, add what you buy, and get a report on how well it matches your
				values. A few minutes, no account.
			</p>
		</div>
		<a href="/quiz" class="btn btn-primary btn-lg banner-cta">Take the quiz</a>
	</section>
</main>

<style>
	.home-main {
		padding-top: 56px;
		padding-bottom: 80px;
		display: flex;
		flex-direction: column;
		gap: 64px;
	}

	.deleted-banner {
		padding: 14px 18px;
		border-radius: 14px;
		background: var(--olive-soft);
		color: var(--olive-ink);
		border: 1.5px solid var(--olive);
		font-weight: 600;
	}

	/* Hero */
	.hero {
		display: flex;
		flex-wrap: wrap;
		gap: 48px;
		align-items: flex-start;
	}

	.hero.single-col .hero-left {
		max-width: 680px;
	}

	.hero-left {
		flex: 1 1 500px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 20px;
	}

	.hero-h1 {
		font-size: clamp(40px, 5.5vw, 60px);
		line-height: 1.02;
		text-shadow: 3px 3px 0 var(--mustard);
	}

	.hero-lead {
		font-size: 18px;
		line-height: 1.55;
		color: var(--ink-2);
		max-width: 540px;
	}

	.search-wrap {
		position: relative;
		display: flex;
		flex-direction: column;
		margin-top: 6px;
	}

	.search-label {
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
		margin-bottom: 8px;
	}

	.search-bar {
		height: 64px;
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 0 8px 0 18px;
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 16px;
		box-shadow: 4px 4px 0 var(--mustard);
	}

	.search-bar.open {
		border-radius: 16px 16px 0 0;
	}

	.search-bar input {
		flex: 1;
		min-width: 0;
		border: none;
		outline: none;
		font-size: 18px;
		background: transparent;
		color: var(--ink);
	}

	.search-submit {
		height: 46px;
		padding: 0 20px;
		border-radius: 999px;
		background: var(--orange);
		border: 2px solid var(--ink);
		color: var(--orange-ink);
		font-size: 15px;
		font-weight: 600;
		flex: none;
	}

	.search-submit:hover {
		background: var(--orange-2);
	}

	.search-dropdown {
		position: absolute;
		top: calc(100% - 2px);
		left: 0;
		right: 0;
		z-index: 20;
		background: var(--card);
		border: 2px solid var(--ink);
		border-top: none;
		border-radius: 0 0 16px 16px;
		box-shadow: 4px 4px 0 var(--mustard);
		overflow: hidden;
	}

	.drop-row {
		min-height: 58px;
		padding: 10px 18px;
		display: flex;
		align-items: center;
		gap: 14px;
		text-decoration: none;
		color: var(--ink);
		border-top: 1px solid var(--line-soft);
	}

	.drop-row:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.kind-pill {
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.5px;
		text-transform: uppercase;
		padding: 3px 8px;
		border-radius: 999px;
		background: var(--ink);
		color: var(--card);
		min-width: 78px;
		text-align: center;
		flex: none;
	}

	.kind-pill.brand {
		background: var(--olive-soft);
		color: var(--olive-ink);
	}

	.drop-text {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.drop-name {
		font-size: 16px;
		font-weight: 600;
	}

	.drop-sub {
		font-size: 13px;
		color: var(--muted);
	}

	.try-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.try-label {
		font-size: 13px;
		color: var(--muted);
	}

	.try-pill {
		min-height: 36px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		color: var(--ink);
		display: inline-flex;
		align-items: center;
		font-size: 13px;
		font-weight: 500;
		text-decoration: none;
	}

	.try-pill:hover {
		background: var(--selected-soft);
		border-color: var(--ink);
		color: var(--ink);
	}

	/* Featured chain carousel */
	.hero-carousel {
		flex: 1 1 360px;
		min-width: 0;
		overflow: hidden;
	}

	.sunset-stripe {
		height: 14px;
		background: linear-gradient(var(--mustard) 0 33%, var(--orange-2) 33% 66%, var(--orange) 66%);
	}

	.carousel-body {
		padding: 24px;
		display: flex;
		flex-direction: column;
	}

	.carousel-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		margin-bottom: 14px;
	}

	.carousel-status {
		font-size: 12px;
		color: var(--muted);
	}

	.slides-stage {
		display: grid;
	}

	.slide-body {
		grid-area: 1 / 1;
		display: flex;
		flex-direction: column;
		min-height: 360px;
		transition: opacity 250ms ease;
	}

	.slide-body.inactive {
		opacity: 0;
		visibility: hidden;
		pointer-events: none;
	}

	.rung-wrap {
		display: flex;
		flex-direction: column;
	}

	.rung-card {
		display: flex;
		align-items: center;
		gap: 14px;
		padding: 14px 16px;
		border-radius: 14px;
		border: 2px solid var(--ink);
		background: var(--card);
		text-decoration: none;
		color: var(--ink);
	}

	.rung-card:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.rung-card.ultimate {
		background: var(--selected-soft);
	}

	.rung-dot {
		width: 40px;
		height: 40px;
		border-radius: 50%;
		border: 2px solid var(--ink);
		flex: none;
		display: flex;
		align-items: center;
		justify-content: center;
		font-size: 18px;
	}

	.rung-text {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.rung-role {
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.6px;
		text-transform: uppercase;
		color: var(--muted);
	}

	.rung-name {
		font-size: 17px;
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.rung-link {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 6px 0 6px 34px;
		font-size: 12px;
		color: var(--muted);
	}

	.slide-foot {
		margin-top: auto;
		padding: 14px 16px;
		border-radius: 14px;
		background: var(--orange-soft);
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.slide-note {
		font-size: 14px;
		line-height: 1.4;
	}

	.record-link {
		font-size: 14px;
		font-weight: 600;
		white-space: nowrap;
	}

	.carousel-controls {
		margin-top: 14px;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.ctrl-btn {
		width: 44px;
		height: 44px;
		border-radius: 50%;
		border: 2px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 0;
	}

	.ctrl-btn:hover {
		background: var(--selected-soft);
	}

	.dot-strip {
		display: flex;
		align-items: center;
		gap: 2px;
		flex-wrap: wrap;
		justify-content: center;
	}

	.dot-hit {
		width: 28px;
		height: 44px;
		border: none;
		background: transparent;
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 0;
	}

	.dot-pill {
		width: 10px;
		height: 10px;
		border-radius: 999px;
		border: 2px solid var(--ink);
		background: var(--card);
		transition: width 200ms;
	}

	.dot-pill.active {
		width: 22px;
		background: var(--orange);
	}

	/* Saved reports strip */
	.saved-sec {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.saved-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		flex-wrap: wrap;
	}

	.saved-head-copy {
		display: flex;
		align-items: baseline;
		gap: 12px;
		flex-wrap: wrap;
	}

	.saved-sub {
		font-size: 13px;
		color: var(--muted);
	}

	.saved-nav {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.saved-nav-btn {
		width: 36px;
		height: 36px;
		border-radius: 50%;
		border: 2px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 0;
		transition: background 140ms, opacity 140ms;
	}

	.saved-nav-btn:hover:not(:disabled) {
		background: var(--selected-soft);
	}

	.saved-nav-btn:disabled {
		opacity: 0.35;
		cursor: default;
	}

	.saved-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 280px), 1fr));
		gap: 16px;
	}

	.saved-rail {
		display: flex;
		gap: 16px;
		overflow-x: auto;
		scroll-snap-type: x mandatory;
		scroll-padding-left: 4px;
		-webkit-overflow-scrolling: touch;
		scrollbar-width: none;
		padding: 4px 8px 10px 4px;
		margin: -4px -8px -10px -4px;
	}

	.saved-rail::-webkit-scrollbar {
		display: none;
	}

	.saved-card {
		padding: 18px 20px;
		text-decoration: none;
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
	}

	.saved-card-rail {
		flex: 0 0 calc((100% - 32px) / 3);
		scroll-snap-align: start;
	}

	@media (max-width: 859px) {
		.saved-card-rail {
			flex: 0 0 calc((100% - 16px) / 2.15);
		}
	}

	@media (max-width: 599px) {
		.saved-card-rail {
			flex: 0 0 84%;
		}
	}

	.saved-card:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.saved-label {
		font-size: 16px;
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		display: -webkit-box;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
	}

	.saved-meta {
		font-size: 13px;
		color: var(--muted);
	}

	/* How it works */
	.how-sec {
		display: flex;
		flex-direction: column;
		gap: 24px;
	}

	.sec-h2 {
		font-size: 34px;
	}

	.how-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 280px), 1fr));
		gap: 20px;
	}

	.how-card {
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.how-num {
		width: 48px;
		height: 48px;
		border-radius: 50%;
		border: 2px solid var(--ink);
		display: flex;
		align-items: center;
		justify-content: center;
		font-size: 22px;
	}

	.how-card h3 {
		font-size: 18px;
		font-weight: 600;
	}

	.how-card p {
		font-size: 15px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	/* Records strip */
	.records-strip {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 20px;
		padding: 24px 0;
		border-top: 2px solid var(--ink);
		border-bottom: 2px solid var(--ink);
	}

	.records-copy {
		display: flex;
		flex-direction: column;
		gap: 4px;
		flex: 0 1 260px;
	}

	.records-copy h2 {
		font-size: 16px;
		font-weight: 700;
	}

	.records-copy span {
		font-size: 14px;
		color: var(--muted);
	}

	.records-pills {
		flex: 1 1 520px;
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		justify-content: flex-end;
	}

	.rec-pill {
		height: 34px;
		padding: 0 12px;
		border-radius: 999px;
		background: var(--fill);
		display: inline-flex;
		align-items: center;
		font-size: 13px;
		font-weight: 600;
	}

	.all-sources-link {
		height: 34px;
		padding: 0 6px;
		display: inline-flex;
		align-items: center;
		font-size: 13px;
		font-weight: 600;
	}

	/* Quiz banner */
	.quiz-banner {
		position: relative;
		overflow: hidden;
		background: var(--mustard-soft);
		border-radius: 24px;
		padding: 40px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 24px;
	}

	.banner-sun {
		position: absolute;
		right: -20px;
		bottom: -2px;
		pointer-events: none;
	}

	.banner-copy {
		position: relative;
		flex: 1 1 420px;
		display: flex;
		flex-direction: column;
		gap: 10px;
		max-width: 560px;
	}

	.banner-h2 {
		font-size: clamp(28px, 3.5vw, 36px);
		line-height: 1.1;
	}

	.banner-copy p {
		font-size: 16px;
		line-height: 1.5;
	}

	.banner-cta {
		position: relative;
		margin-right: 160px;
	}

	@media (max-width: 900px) {
		.banner-cta {
			margin-right: 0;
		}
		.records-pills {
			justify-content: flex-start;
		}
	}

	@media (max-width: 899px) {
		.home-main {
			flex: 1 0 auto;
			justify-content: center;
			padding: 24px 20px 110px;
			gap: 24px;
		}

		.hero {
			gap: 0;
		}

		.hero-left {
			flex: 1 1 100%;
			gap: 30px;
		}

		.hero-left > .eyebrow,
		.hero-lead,
		.hero-carousel,
		.saved-sec,
		.how-sec,
		.records-strip,
		.quiz-banner {
			display: none;
		}

		.hero-h1 {
			font-size: 44px;
			line-height: 1.04;
			letter-spacing: -1.2px;
			text-shadow: 3px 3px 0 var(--mustard);
		}

		.search-wrap {
			margin-top: 0;
		}

		.search-label {
			position: absolute;
			width: 1px;
			height: 1px;
			padding: 0;
			margin: -1px;
			overflow: hidden;
			clip: rect(0, 0, 0, 0);
			white-space: nowrap;
			border: 0;
		}

		.search-bar {
			height: 60px;
			gap: 10px;
			padding: 0 7px 0 16px;
		}

		.search-bar svg {
			width: 20px;
			height: 20px;
			stroke: var(--ink-2);
			flex: none;
		}

		.search-bar input {
			font-size: 17px;
			min-height: 44px;
		}

		.search-submit {
			height: 44px;
			padding: 0 16px;
			font-size: 15px;
		}

		.try-row {
			margin: -18px -20px 0;
			padding: 2px 20px;
			flex-wrap: nowrap;
			overflow-x: auto;
			-webkit-overflow-scrolling: touch;
			scrollbar-width: none;
			gap: 8px;
		}

		.try-row::-webkit-scrollbar {
			display: none;
		}

		.try-label {
			flex: none;
		}

		.try-pill {
			flex: none;
			min-height: 44px;
			min-width: 44px;
			padding: 2px 0;
			border: none;
			background: transparent;
		}

		.try-pill:hover {
			background: transparent;
		}

		.try-pill-face {
			display: inline-flex;
			align-items: center;
			justify-content: center;
			min-height: 40px;
			padding: 0 14px;
			border-radius: 999px;
			border: 1.5px solid var(--control);
			background: var(--card);
			color: var(--ink);
			font-size: 14px;
			font-weight: 500;
			white-space: nowrap;
		}

		.try-pill:hover .try-pill-face {
			background: var(--selected-soft);
			border-color: var(--ink);
		}
	}
</style>
