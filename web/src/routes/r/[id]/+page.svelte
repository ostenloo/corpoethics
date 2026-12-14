<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { browser } from '$app/environment';
	import { page } from '$app/stores';
	import { createBrowserApi } from '$lib/api/client';
	import { captureEditFragment, forgetSavedReport } from '$lib/reports';
	import { formatDate, formatMoney } from '$lib/format';
	import ReportErrorModal from '$lib/components/ReportErrorModal.svelte';
	import ConfirmModal from '$lib/components/ConfirmModal.svelte';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const report = $derived(data.report);
	const profileId = $derived(data.profileId);

	let editToken = $state<string | null>(null);
	let copiedShare = $state(false);
	let errorModalOpen = $state(false);
	let deleting = $state(false);
	let deleteConfirm = $state(false);
	let deleteErr = $state('');

	function snapStep(b: number, availableKeys: string[]): string {
		const target = Math.round(b * 100);
		if (availableKeys.includes(String(target))) return String(target);
		let best = availableKeys[0] ?? '0';
		let bestDiff = Infinity;
		for (const k of availableKeys) {
			const diff = Math.abs(Number(k) - target);
			if (diff < bestDiff) {
				bestDiff = diff;
				best = k;
			}
		}
		return best;
	}

	// "Compare with my values" on a company page links here with ?company=<id>
	// (spec v3): the report opens focused on the products that company is behind.
	const focusCompany = $derived($page.url.searchParams.get('company') || '');
	const focusNode = $derived.by(() => {
		if (!focusCompany) return null;
		for (const p of report.products) {
			const hit = p.lineage.find((n) => n.entity_id === focusCompany || n.slug === focusCompany);
			if (hit) return hit;
		}
		return null;
	});
	const focusName = $derived(
		focusNode?.name || $page.url.searchParams.get('company_name') || 'this company'
	);
	const focusHref = $derived(
		focusNode?.slug || $page.url.searchParams.get('company_slug') || focusCompany
	);
	const shownProducts = $derived(
		focusCompany
			? report.products.filter((p) =>
					p.lineage.some((n) => n.entity_id === focusCompany || n.slug === focusCompany)
				)
			: report.products
	);

	onMount(() => {
		if (focusCompany) {
			document.getElementById('products')?.scrollIntoView({ block: 'start' });
		}
	});

	const balanceKeys = $derived(Object.keys(report.by_balance ?? {}));
	let balanceStep = $state<string>('50');

	$effect(() => {
		balanceStep = snapStep(report.balance ?? 0, balanceKeys);
	});

	const activeStep = $derived(
		report.by_balance?.[balanceStep] ??
			report.by_balance?.[balanceKeys[0] ?? '0'] ?? {
				overall: { fit: null, values: null, closeness: null },
				swaps: [],
				summary: []
			}
	);

	const showBalanceControl = $derived(
		report.effective_mode === 'both' && balanceKeys.length > 1
	);

	const balanceOptions: { key: string; label: string }[] = [
		{ key: '0', label: 'All values' },
		{ key: '25', label: 'Mostly values' },
		{ key: '50', label: 'Even' },
		{ key: '75', label: 'Mostly politics' },
		{ key: '100', label: 'All politics' }
	];

	const modeEyebrow = $derived.by(() => {
		if (report.effective_mode === 'both') return 'Your report · Values and politics';
		if (report.effective_mode === 'politics') return 'Your report · Politics';
		return 'Your report · Values';
	});

	const politicsWeight = $derived(Number(balanceStep));
	const valuesWeight = $derived(100 - politicsWeight);

	onMount(() => {
		editToken = captureEditFragment(profileId, {
			mode: report.mode,
			length: report.length,
			products: (report.products ?? []).map((p) => p.label)
		});
	});

	async function pickBalance(key: string) {
		balanceStep = key;
		if (!editToken) return;
		try {
			const api = createBrowserApi();
			await api.PATCH('/v1/profiles/{id}', {
				params: {
					path: { id: profileId },
					header: { 'X-Edit-Token': editToken }
				},
				body: {
					fit_politics_weight: Number(key) / 100
				}
			});
		} catch {
			// non-fatal: UI still reflects chosen step
		}
	}

	async function copyShareLink() {
		if (!browser) return;
		const url = `${window.location.origin}/r/${profileId}`;
		let ok = false;
		try {
			if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
				await navigator.clipboard.writeText(url);
				ok = true;
			}
		} catch {
			ok = false;
		}
		if (!ok) {
			try {
				const ta = document.createElement('textarea');
				ta.value = url;
				ta.style.position = 'fixed';
				ta.style.opacity = '0';
				document.body.appendChild(ta);
				ta.select();
				ok = document.execCommand('copy');
				document.body.removeChild(ta);
			} catch {
				ok = false;
			}
		}
		if (ok) {
			copiedShare = true;
			setTimeout(() => (copiedShare = false), 2000);
		}
	}

	async function handleDelete() {
		if (!editToken) return;
		deleting = true;
		deleteErr = '';
		try {
			const api = createBrowserApi();
			const { error } = await api.DELETE('/v1/profiles/{id}', {
				params: {
					path: { id: profileId },
					header: { 'X-Edit-Token': editToken }
				}
			});
			if (error) {
				deleteErr = error.detail || 'Could not delete your report.';
				return;
			}
			forgetSavedReport(profileId);
			await goto('/?deleted=1');
		} catch {
			deleteErr = 'Network error while deleting report.';
		} finally {
			deleting = false;
		}
	}

	function partsLabel(values: number | null | undefined, closeness: number | null | undefined, basis: string): string {
		if (basis === 'values') {
			return values != null ? `values ${values} · values only` : 'values only';
		}
		if (basis === 'politics') {
			return closeness != null ? `politics ${closeness} · politics only` : 'politics only';
		}
		const parts: string[] = [];
		if (values != null) parts.push(`values ${values}`);
		if (closeness != null) parts.push(`politics ${closeness}`);
		return parts.join(' · ');
	}

	function statusChipClass(status: string): string {
		switch (status) {
			case 'adjudicated':
			case 'admitted':
				return 'chip-rust';
			case 'settled':
			case 'charged':
				return 'chip-orange';
			default:
				return 'chip-fill';
		}
	}

	function barColor(score: number): string {
		return score < 50 ? 'var(--orange)' : 'var(--olive)';
	}

	function scoreTone(score: number): string {
		if (score < 50) return 'var(--orange)';
		if (score < 70) return 'var(--ink)';
		return 'var(--olive)';
	}
</script>

<svelte:head>
	<title>Your report · corpoethics</title>
</svelte:head>

<main class="wrap report-main">
	<!-- Action strip -->
	<div class="report-actions-bar">
		<div class="eyebrow">{modeEyebrow}</div>
		<div class="report-actions">
			{#if report.has_political_position}
				<a href="/r/{profileId}/map" class="action-link">Your alignment map</a>
			{/if}
			<a href="#methods" class="action-link">How scores work</a>
			{#if editToken}
				<a href="/quiz?edit={profileId}" class="btn btn-secondary btn-sm">Edit answers</a>
			{/if}
			<button type="button" class="btn-ink btn-sm" onclick={copyShareLink}>
				{copiedShare ? 'Link copied!' : 'Copy share link'}
			</button>
		</div>
	</div>

	<!-- Hero: summary bullets + overall fit card -->
	<section class="hero-grid">
		<div class="hero-summary">
			<h1 class="display report-h1">How well your stuff fits you</h1>
			{#if activeStep.summary.length > 0}
				<ul class="summary-list">
					{#each activeStep.summary as bullet, idx (idx)}
						<li>{bullet.text}</li>
					{/each}
				</ul>
			{:else}
				<p class="muted-lead">
					We matched {report.products.length}
					{report.products.length === 1 ? 'product' : 'products'} in your list.
				</p>
			{/if}
		</div>

		<div class="card-shadow overall-card">
			<div class="overall-kicker">Overall fit of what you use</div>
			<div class="overall-score-row">
				<span class="display overall-num">
					{activeStep.overall.fit != null ? activeStep.overall.fit : '—'}
				</span>
				{#if activeStep.overall.fit != null}
					<span class="overall-denom">/ 100</span>
				{/if}
			</div>
			<div class="overall-parts">
				{#if report.effective_mode !== 'politics'}
					<div class="part-col">
						<span class="part-label">Values match</span>
						<span class="part-val">
							{activeStep.overall.values != null ? activeStep.overall.values : '—'}
						</span>
					</div>
				{/if}
				{#if report.has_political_position && report.effective_mode !== 'values'}
					<div class="part-col">
						<span class="part-label">Political closeness</span>
						<span class="part-val">
							{activeStep.overall.closeness != null ? activeStep.overall.closeness : '—'}
						</span>
					</div>
				{/if}
			</div>
			<div class="overall-foot">Weighted by how often you use each product.</div>
		</div>
	</section>

	<!-- Balance control (Both mode only) -->
	{#if showBalanceControl}
		<section aria-labelledby="balance-heading" class="balance-panel">
			<div class="balance-controls">
				<h2 id="balance-heading" class="display balance-h2">Balance values and politics</h2>
				<div role="radiogroup" aria-labelledby="balance-heading" class="balance-group">
					{#each balanceOptions as opt (opt.key)}
						{#if balanceKeys.includes(opt.key)}
							<label class="balance-option">
								<input
									type="radio"
									name="report-balance"
									value={opt.key}
									checked={balanceStep === opt.key}
									onchange={() => pickBalance(opt.key)}
								/>
								<span class="balance-choice">
									<span class="balance-dot" aria-hidden="true"></span>
									{opt.label}
								</span>
							</label>
						{/if}
					{/each}
				</div>
			</div>
			<div class="balance-breakdown">
				<div class="balance-weights" aria-hidden="true">
					<span><strong>{valuesWeight}%</strong> Values</span>
					<span><strong>{politicsWeight}%</strong> Politics</span>
				</div>
				<div class="balance-meter" style:--values-weight="{valuesWeight}%" aria-hidden="true"></div>
				<p class="balance-formula" role="status">
					Fit = values match × {valuesWeight}% + political closeness × {politicsWeight}%
				</p>
			</div>
		</section>
	{/if}

	<!-- Best swaps for you -->
	{#if activeStep.swaps.length > 0}
		<section class="report-sec">
			<div class="sec-head">
				<h2 class="display sec-h2">Best swaps for you</h2>
				{#if report.has_political_position}
					<a href="/r/{profileId}/map" class="sec-link">See everyone on the alignment map →</a>
				{/if}
			</div>

			<div class="swaps-grid">
				{#each activeStep.swaps as sw (sw.item_id)}
					<article class="card-shadow swap-card">
						<div class="swap-top">
							<h3>{sw.product}</h3>
							<span class="swap-usage">Used {sw.usage}</span>
						</div>

						{#if sw.kind === 'none'}
							<div class="swap-none-box">
								<div class="now-box">
									<span class="mark-row">
										<span class="dot-owner" aria-hidden="true"></span>
										Now
									</span>
									<a href="/e/{sw.owner_slug || sw.owner_id}" class="co-name">{sw.owner_name}</a>
									<span class="display fit-big">{sw.owner_fit != null ? sw.owner_fit : '—'}</span>
									<span class="parts-sub">
										{partsLabel(sw.owner_values, sw.owner_closeness, sw.fit_basis)}
									</span>
								</div>
								<div class="no-alt-note">
									No alternatives found for {sw.category || 'this category'} yet.
								</div>
							</div>
						{:else}
							{@const better = sw.kind === 'swap'}
							<div class="swap-compare">
								<div class="now-box">
									<span class="mark-row">
										<span class="dot-owner" aria-hidden="true"></span>
										Now
									</span>
									<a href="/e/{sw.owner_slug || sw.owner_id}" class="co-name">{sw.owner_name}</a>
									<span class="display fit-big">{sw.owner_fit != null ? sw.owner_fit : '—'}</span>
									<span class="parts-sub">
										{partsLabel(sw.owner_values, sw.owner_closeness, sw.fit_basis)}
									</span>
								</div>

								<svg
									width="22"
									height="22"
									viewBox="0 0 24 24"
									fill="none"
									stroke="#3B2A1E"
									stroke-width="2.5"
									stroke-linecap="round"
									stroke-linejoin="round"
									aria-hidden="true"
									class="swap-arrow"
								>
									<path d="M5 12h14M13 6l6 6-6 6" />
								</svg>

								<div class="best-box" class:better>
									<span class="mark-row">
										<span class="dot-alt" aria-hidden="true"></span>
										{better ? 'Best swap' : 'Best alternative'}
									</span>
									{#if sw.best}
										<a href="/e/{sw.best_slug || sw.best}" class="co-name">{sw.best_name}</a>
									{:else}
										<span class="co-name">{sw.best_name}</span>
									{/if}
									<span class="fit-gain-row">
										<span class="display fit-big">{sw.best_fit != null ? sw.best_fit : '—'}</span>
										<span class="gain-pill" class:better>
											{sw.gain > 0 ? `+${sw.gain}` : sw.gain}
										</span>
									</span>
									<span class="parts-sub">
										{partsLabel(sw.best_values, sw.best_closeness, sw.fit_basis)}
									</span>
								</div>
							</div>

							<div class="swap-verdict">
								{#if better}
									Switching to {sw.best_name} raises this product’s fit by {sw.gain} points.
								{:else}
									Keep it: {sw.owner_name} already fits you better than its alternatives.
								{/if}
							</div>

							{#if sw.others && sw.others.length > 0}
								<div class="swap-others">
									Also:
									{#each sw.others as other, j (other.entity_id)}
										{j > 0 ? ', ' : ' '}
										<a href="/e/{other.slug || other.entity_id}">{other.name}</a> ({other.fit ?? '—'})
									{/each}
								</div>
							{/if}
						{/if}
					</article>
				{/each}
			</div>
		</section>
	{/if}

	<!-- Your values vs. your stuff (only covered issues, never coverage: none) -->
	{#if report.issue_bars.length > 0}
		<section class="report-sec">
			<h2 class="display sec-h2">Your values vs. your stuff</h2>
			<p class="sec-lead">
				How the companies behind your products score on each issue you rated, 0–100, higher is
				cleaner. Weighted by how often you use each one.
			</p>
			<div class="card-shadow bars-card">
				{#each report.issue_bars as bar (bar.issue)}
					<div class="bar-row">
						<div class="bar-name">{bar.label}</div>
						<div class="bar-track" aria-hidden="true">
							<div
								class="bar-fill"
								style="width: {Math.max(2, Math.min(100, bar.score))}%; background: {barColor(bar.score)}"
							></div>
						</div>
						<div class="bar-val" style="color: {scoreTone(bar.score)}">{bar.score}</div>
					</div>
				{/each}
			</div>
		</section>
	{/if}

	<!-- What's behind your products -->
	<section class="report-sec" id="products">
		<h2 class="display sec-h2">What’s behind your products</h2>
		{#if focusCompany}
			<div class="focus-banner" role="status">
				{#if shownProducts.length > 0}
					<span>
						Showing the {shownProducts.length === 1 ? 'product' : `${shownProducts.length} products`}
						in this report that <strong>{focusName}</strong> is behind.
					</span>
				{:else}
					<span>
						None of the products in this report lead back to <strong>{focusName}</strong>.
					</span>
				{/if}
				<span class="focus-links">
					<a href="/e/{focusHref}">Back to {focusName}</a>
					<a href="/r/{profileId}" data-sveltekit-noscroll>Show all products</a>
				</span>
			</div>
		{/if}
		<div class="products-grid">
			{#each shownProducts as prod (prod.item_id)}
				<article class="card prod-card">
					<div class="prod-head">
						<h3>{prod.label}</h3>
						<span class="prod-usage">Used {prod.usage}</span>
					</div>

					<div class="chain-row" aria-label="Ownership chain for {prod.label}">
						{#each prod.lineage as node, i (node.entity_id + '-' + i)}
							<div class="chain-node">
								<a href="/e/{node.slug || node.entity_id}" class="chain-pill">{node.name}</a>
								{#if i < prod.lineage.length - 1}
									<svg
										width="14"
										height="14"
										viewBox="0 0 24 24"
										fill="none"
										stroke="#6E5A48"
										stroke-width="2"
										stroke-linecap="round"
										aria-hidden="true"
									>
										<path d="M9 6l6 6-6 6" />
									</svg>
								{/if}
							</div>
						{/each}
					</div>

					<div class="inc-block">
						<div class="eyebrow-muted">Top incidents</div>
						{#if prod.incidents.length === 0}
							<p class="no-inc">No enforcement incidents on file for this parent group.</p>
						{:else}
							{#each prod.incidents as inc (inc.id)}
								<div class="inc-row">
									<div class="inc-title">{inc.title}</div>
									<div class="inc-meta">
										<span class="chip {statusChipClass(inc.status)}">{inc.status_phrase}</span>
										<span>
											{[
												inc.agency || inc.source_name,
												inc.year ? String(inc.year) : '',
												inc.penalty_usd ? formatMoney(inc.penalty_usd) : ''
											]
												.filter(Boolean)
												.join(' · ')}
										</span>
										{#if inc.source_url}
											<a
												href={inc.source_url}
												target="_blank"
												rel="noopener noreferrer"
												class="src-link"
											>
												Source
											</a>
										{/if}
									</div>
								</div>
							{/each}
						{/if}
					</div>
				</article>
			{/each}
		</div>

		{#if report.unmatched.length > 0}
			<p class="unmatched-line">
				Not scored yet: <strong>{report.unmatched.join(', ')}</strong>. We couldn’t match
				{report.unmatched.length === 1 ? 'it' : 'them'} to a company; we’ll look again.
			</p>
		{/if}
	</section>

	<!-- Methods footer -->
	<section id="methods" class="methods-sec">
		<div class="methods-copy">
			<h2 class="display methods-h2">How these scores work</h2>
			<p>
				<strong>Values match</strong> compares each company’s public enforcement record with the
				issues you rated. Incidents are weighed by severity, legal outcome and age, and roll up
				through ownership. Issues without records aren’t scored.
			</p>
			<p>
				<strong>Political closeness</strong> is 100 minus the distance between you and the company on
				the alignment map. The company’s position comes from how the lawmakers it funds voted on the
				questions you answered.
			</p>
			<p>
				<strong>Fit</strong> blends the two using the balance you choose above. Swaps are ranked by
				fit.
			</p>
			<p>
				Scoring version {report.scoring_version}
				{#if report.as_of}
					· Data as of {formatDate(report.as_of)}
				{/if}
				· Reports nobody opens for 12 months are deleted.
			</p>
		</div>

		<div class="methods-links">
			<a href="/sources" class="method-link">Sources</a>
			<button type="button" class="method-link-btn" onclick={() => (errorModalOpen = true)}>
				Report an error
			</button>
			{#if editToken}
				<button
					type="button"
					class="btn btn-danger btn-sm"
					onclick={() => {
						deleteErr = '';
						deleteConfirm = true;
					}}
				>
					Delete my report
				</button>
			{/if}
		</div>
	</section>
</main>

<ConfirmModal
	open={deleteConfirm}
	title="Delete your report?"
	message="This permanently deletes your quiz answers, your product list, and your share link. This can’t be undone."
	confirmLabel="Yes, delete"
	busy={deleting}
	busyLabel="Deleting…"
	errorText={deleteErr}
	onConfirm={handleDelete}
	onCancel={() => (deleteConfirm = false)}
/>

<ReportErrorModal
	targetKind="report"
	targetId={profileId}
	targetLabel="Your report"
	open={errorModalOpen}
	onClose={() => (errorModalOpen = false)}
/>

<style>
	.focus-banner {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 8px 16px;
		padding: 12px 16px;
		border-radius: 14px;
		background: var(--selected-soft);
		border: 1.5px solid var(--ink);
		font-size: 14px;
	}

	.focus-links {
		display: flex;
		flex-wrap: wrap;
		gap: 4px 16px;
		font-weight: 600;
	}

	.report-main {
		padding-top: 32px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 40px;
	}

	.report-actions-bar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.report-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.action-link {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding: 0 10px;
		font-size: 14px;
		font-weight: 500;
		color: var(--muted);
		text-decoration: none;
	}

	.action-link:hover {
		color: var(--ink);
	}

	.btn-sm {
		min-height: 44px;
		padding: 0 16px;
		font-size: 14px;
	}

	.btn-ink {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		border: none;
		border-radius: 999px;
		background: var(--ink);
		color: var(--card);
		font-weight: 600;
	}

	.btn-ink:hover {
		background: var(--orange);
		color: var(--orange-ink);
	}

	.hero-grid {
		display: flex;
		flex-wrap: wrap;
		gap: 40px;
		align-items: flex-start;
	}

	.hero-summary {
		flex: 999 1 520px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.report-h1 {
		font-size: clamp(34px, 4.5vw, 48px);
		line-height: 1.05;
	}

	.summary-list {
		padding-left: 20px;
		display: flex;
		flex-direction: column;
		gap: 10px;
		font-size: 17px;
		line-height: 1.5;
		max-width: 640px;
	}

	.muted-lead {
		font-size: 17px;
		color: var(--ink-2);
	}

	.overall-card {
		flex: 1 1 300px;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.overall-kicker {
		font-size: 14px;
		color: var(--muted);
	}

	.overall-score-row {
		display: flex;
		align-items: baseline;
		gap: 6px;
	}

	.overall-num {
		font-size: 84px;
		line-height: 0.9;
	}

	.overall-denom {
		font-size: 20px;
		color: var(--muted);
	}

	.overall-parts {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
		gap: 12px;
		border-top: 1px solid var(--line);
		padding-top: 14px;
	}

	.part-col {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.part-label {
		font-size: 12px;
		color: var(--muted);
	}

	.part-val {
		font-size: 22px;
		font-weight: 700;
	}

	.overall-foot {
		font-size: 12px;
		line-height: 1.45;
		color: var(--muted);
	}

	/* Balance control */
	.balance-panel {
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 18px;
		box-shadow: 4px 4px 0 var(--mustard);
		padding: 24px;
		display: grid;
		grid-template-columns: minmax(0, 3fr) minmax(230px, 2fr);
		align-items: center;
		gap: 24px;
	}

	.balance-controls {
		display: grid;
		gap: 14px;
	}

	.balance-h2 {
		font-size: clamp(22px, 3vw, 28px);
		line-height: 1.12;
	}

	.balance-group {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: minmax(0, 1fr);
		gap: 6px;
	}

	.balance-option {
		position: relative;
		display: grid;
		cursor: pointer;
	}

	.balance-option input {
		position: absolute;
		inset: 0;
		width: 100%;
		height: 100%;
		margin: 0;
		opacity: 0;
		cursor: inherit;
	}

	.balance-choice {
		display: grid;
		grid-template-rows: auto 1fr;
		justify-items: center;
		align-items: center;
		gap: 6px;
		min-height: 64px;
		padding: 8px 2px;
		border: 1px solid var(--line);
		border-radius: 10px;
		background: var(--paper);
		color: var(--ink);
		font-size: clamp(12px, 1.5vw, 14px);
		font-weight: 600;
		line-height: 1.15;
		text-align: center;
	}

	.balance-dot {
		width: 12px;
		height: 12px;
		border: 1.5px solid var(--control);
		border-radius: 50%;
	}

	@media (hover: hover) {
		.balance-option:hover .balance-choice {
			border-color: var(--ink);
		}
	}

	.balance-option input:checked + .balance-choice {
		border-color: var(--ink);
		background: var(--ink);
		color: var(--card);
	}

	.balance-option input:checked + .balance-choice .balance-dot {
		border-color: var(--mustard);
		background: var(--mustard);
		box-shadow: inset 0 0 0 2px var(--ink);
	}

	.balance-option input:focus-visible + .balance-choice {
		outline: 3px solid var(--blue);
		outline-offset: 2px;
	}

	.balance-breakdown {
		display: grid;
		gap: 8px;
		padding: 14px 16px;
		border: 1px solid var(--line);
		border-radius: 12px;
		background: var(--paper);
	}

	.balance-weights {
		display: flex;
		justify-content: space-between;
		gap: 8px;
		font-size: 13px;
	}

	.balance-weights strong {
		font-variant-numeric: tabular-nums;
	}

	.balance-meter {
		height: 10px;
		border: 1px solid var(--ink);
		border-radius: 999px;
		background: linear-gradient(to right, var(--mustard) var(--values-weight), var(--rust) var(--values-weight));
	}

	.balance-formula {
		color: var(--ink-2);
		font-size: 13px;
		line-height: 1.4;
	}

	@media (max-width: 760px) {
		.balance-panel {
			grid-template-columns: minmax(0, 1fr);
			gap: 16px;
			padding: 16px;
		}
	}

	@media (max-width: 360px) {
		.balance-panel {
			padding: 12px;
		}

		.balance-group {
			gap: 4px;
		}
	}

	/* Sections */
	.report-sec {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.sec-head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		gap: 12px;
	}

	.sec-h2 {
		font-size: 26px;
	}

	.sec-lead {
		font-size: 15px;
		color: var(--muted);
	}

	.sec-link {
		font-size: 14px;
		font-weight: 600;
		padding: 8px 0;
	}

	/* Swaps */
	.swaps-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(480px, 100%), 1fr));
		gap: 16px;
	}

	.swap-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.swap-top {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: 12px;
	}

	.swap-top h3 {
		font-size: 18px;
		font-weight: 600;
	}

	.swap-usage {
		font-size: 13px;
		color: var(--muted);
	}

	.swap-compare {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
		align-items: center;
		gap: 12px;
	}

	.swap-none-box {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.no-alt-note {
		font-size: 14px;
		color: var(--muted);
	}

	.now-box,
	.best-box {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 12px;
		border-radius: 12px;
		background: var(--fill);
	}

	.best-box.better {
		background: var(--olive-soft);
	}

	.mark-row {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		color: var(--ink-2);
	}

	.dot-owner {
		width: 9px;
		height: 9px;
		border-radius: 50%;
		background: var(--orange);
		flex: none;
	}

	.dot-alt {
		width: 8px;
		height: 8px;
		border-radius: 2px;
		transform: rotate(45deg);
		background: var(--blue);
		flex: none;
	}

	.co-name {
		font-size: 15px;
		font-weight: 600;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		text-decoration: none;
	}

	.co-name:hover {
		text-decoration: underline;
	}

	.fit-big {
		font-size: 28px;
		line-height: 1;
	}

	.fit-gain-row {
		display: flex;
		align-items: baseline;
		gap: 8px;
	}

	.gain-pill {
		font-size: 13px;
		font-weight: 700;
		padding: 2px 8px;
		border-radius: 999px;
		background: var(--line);
		color: var(--ink);
	}

	.gain-pill.better {
		background: var(--olive);
		color: var(--card);
	}

	.parts-sub {
		font-size: 12px;
		color: var(--muted);
	}

	.swap-verdict {
		font-size: 14px;
		line-height: 1.45;
	}

	.swap-others {
		font-size: 13px;
		color: var(--muted);
	}

	/* Issue bars */
	.bars-card {
		padding: 20px 24px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.bar-row {
		display: grid;
		grid-template-columns: minmax(120px, 210px) minmax(0, 1fr) 52px;
		align-items: center;
		gap: 16px;
	}

	.bar-name {
		font-size: 15px;
		font-weight: 500;
	}

	.bar-track {
		height: 14px;
		border-radius: 7px;
		background: var(--fill);
		overflow: hidden;
	}

	.bar-fill {
		height: 100%;
		border-radius: 7px;
	}

	.bar-val {
		font-size: 14px;
		font-weight: 600;
		text-align: right;
		font-variant-numeric: tabular-nums;
	}

	/* Products */
	.products-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(340px, 100%), 1fr));
		gap: 16px;
	}

	.prod-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.prod-head {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.prod-head h3 {
		font-size: 18px;
		font-weight: 600;
	}

	.prod-usage {
		font-size: 13px;
		color: var(--muted);
	}

	.chain-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}

	.chain-node {
		display: flex;
		align-items: center;
		gap: 6px;
	}

	.chain-pill {
		font-size: 13px;
		font-weight: 500;
		padding: 4px 10px;
		border-radius: 999px;
		background: var(--fill);
		text-decoration: none;
	}

	.chain-pill:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.inc-block {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.no-inc {
		font-size: 14px;
		color: var(--muted);
	}

	.inc-row {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding-bottom: 10px;
		border-bottom: 1px solid var(--fill);
	}

	.inc-row:last-child {
		border-bottom: none;
		padding-bottom: 0;
	}

	.inc-title {
		font-size: 14px;
		font-weight: 500;
		line-height: 1.35;
	}

	.inc-meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		font-size: 12px;
		color: var(--muted);
	}

	.src-link {
		font-weight: 600;
	}

	.unmatched-line {
		font-size: 14px;
		color: var(--muted);
	}

	.unmatched-line strong {
		color: var(--ink);
	}

	/* Methods */
	.methods-sec {
		border-top: 1px solid var(--line);
		padding-top: 28px;
		display: flex;
		flex-wrap: wrap;
		gap: 32px;
		justify-content: space-between;
	}

	.methods-copy {
		flex: 1 1 520px;
		display: flex;
		flex-direction: column;
		gap: 8px;
		font-size: 14px;
		line-height: 1.5;
		color: var(--muted);
	}

	.methods-copy strong {
		color: var(--ink);
	}

	.methods-h2 {
		font-size: 20px;
		margin-bottom: 4px;
	}

	.methods-links {
		display: flex;
		flex-direction: column;
		gap: 8px;
		align-items: flex-start;
	}

	.method-link,
	.method-link-btn {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		font-size: 14px;
		font-weight: 500;
		background: none;
		border: none;
		padding: 0;
		color: var(--ink);
		text-decoration: underline;
	}

	@media (max-width: 600px) {
		.swap-compare {
			grid-template-columns: 1fr;
		}
		.swap-arrow {
			transform: rotate(90deg);
			justify-self: center;
		}
	}
</style>
