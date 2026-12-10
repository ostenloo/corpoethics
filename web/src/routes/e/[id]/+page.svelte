<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/stores';
	import { createBrowserApi } from '$lib/api/client';
	import {
		formatFullDate,
		formatKind,
		formatShortDate,
		formatUSD,
		humanizeIssue,
		humanizeSource,
		statusMeta
	} from '$lib/format';
	import ReportErrorModal from '$lib/components/ReportErrorModal.svelte';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const entity = $derived(data.entity);
	const isUltimate = $derived(data.ultimateParentId === entity.id);

	let errorModalOpen = $state(false);
	let issueFilter = $state('');
	let issueMenuOpen = $state(false);
	let issueMenuWrap = $state<HTMLDivElement | null>(null);

	type SubRow = PageData['subsidiaries'][number];
	let subsidiaries = $state<SubRow[]>([]);
	let subNextCursor = $state<string | null>(null);
	let loadingMoreSubs = $state(false);
	let subsCollapsed = $state(false);
	let subFilter = $state('');
	let initialSubCount = $state(25);

	onMount(() => {
		const onDocClick = (e: MouseEvent) => {
			if (issueMenuOpen && issueMenuWrap && !issueMenuWrap.contains(e.target as Node)) {
				issueMenuOpen = false;
			}
		};
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape' && issueMenuOpen) {
				issueMenuOpen = false;
			}
		};
		document.addEventListener('click', onDocClick);
		document.addEventListener('keydown', onKey);
		return () => {
			document.removeEventListener('click', onDocClick);
			document.removeEventListener('keydown', onKey);
		};
	});

	// Group leaf issues under their parent category for a clean dropdown menu
	const groupedIssues = $derived.by(() => {
		const all = data.issues ?? [];
		const parents = new Map<string, string>();
		for (const iss of all) {
			if (!iss.parent_code) parents.set(iss.code, iss.name);
		}
		const groups = new Map<string, { group: string; items: typeof all }>();
		for (const iss of all) {
			if (!iss.parent_code) continue;
			const gName = parents.get(iss.parent_code) || 'Other';
			let bucket = groups.get(iss.parent_code);
			if (!bucket) {
				bucket = { group: gName, items: [] };
				groups.set(iss.parent_code, bucket);
			}
			bucket.items.push(iss);
		}
		// Fallback if fixture only supplies flat issues without parent_code
		if (groups.size === 0 && all.length > 0) {
			return [{ group: '', items: all }];
		}
		return Array.from(groups.values());
	});

	const activeIssueLabel = $derived(
		issueFilter ? issueName(issueFilter) : 'All issues'
	);

	function pickIssue(code: string) {
		issueFilter = code;
		issueMenuOpen = false;
		applyFilter({ issue: code || null });
	}

	function formatSignalMetric(metric: string): string {
		const map: Record<string, string> = {
			ghgrp_co2e_tonnes: 'Greenhouse gas emissions (t CO₂e)',
			b_impact_score: 'B Impact Score'
		};
		return map[metric] || metric.replace(/_/g, ' ');
	}

	function formatSignalValue(metric: string, val: number | null | undefined): string {
		if (val == null) return 'Certified';
		if (metric === 'ghgrp_co2e_tonnes') {
			if (val >= 1e6) return `${(val / 1e6).toFixed(1)}M t`;
			if (val >= 1e3) return `${Math.round(val / 1e3).toLocaleString('en-US')}K t`;
			return `${Math.round(val).toLocaleString('en-US')} t`;
		}
		return Number.isInteger(val) ? String(val) : val.toFixed(1);
	}

	$effect(() => {
		issueFilter = data.filters.issue || '';
	});

	$effect(() => {
		// Reset expanded list whenever navigating to a different entity
		void data.entity.id;
		subsidiaries = [...(data.subsidiaries ?? [])];
		subNextCursor = data.subNextCursor ?? null;
		initialSubCount = subsidiaries.length;
		subsCollapsed = false;
		subFilter = '';
	});

	const visibleSubsidiaries = $derived.by(() => {
		const q = subFilter.trim().toLowerCase();
		const base = subsCollapsed ? subsidiaries.slice(0, initialSubCount) : subsidiaries;
		if (!q) return base;
		return base.filter((s) => (s.name || '').toLowerCase().includes(q));
	});

	async function loadMoreSubsidiaries() {
		if (subsCollapsed) {
			subsCollapsed = false;
			return;
		}
		if (!subNextCursor || loadingMoreSubs) return;
		loadingMoreSubs = true;
		try {
			const api = createBrowserApi();
			const res = await api.GET('/v1/entities/{id}/subsidiaries', {
				params: {
					path: { id: entity.id },
					query: { limit: 50, cursor: subNextCursor }
				}
			});
			const incoming = res.data?.subsidiaries ?? [];
			const seen = new Set(subsidiaries.map((s) => s.id));
			const appended = incoming.filter((s) => !seen.has(s.id));
			subsidiaries = [...subsidiaries, ...appended];
			subNextCursor = res.data?.next_cursor ?? null;
		} finally {
			loadingMoreSubs = false;
		}
	}

	// Spec v3: Omit every issue with coverage: none or null score (never show "Not enough data").
	const coveredScores = $derived(
		(data.scores ?? []).filter((s) => s.coverage !== 'none' && s.score !== null && s.score !== undefined)
	);

	const issueLabelByCode = $derived.by(() => {
		const m: Record<string, string> = {};
		for (const iss of data.issues ?? []) m[iss.code] = iss.name;
		return m;
	});

	function issueName(code: string): string {
		return issueLabelByCode[code] || humanizeIssue(code);
	}

	function scoreColor(s: number): string {
		if (s < 50) return 'var(--orange)';
		if (s < 70) return 'var(--ink)';
		return 'var(--olive)';
	}

	function chipToneClass(status: string): string {
		const m = statusMeta(status);
		if (m.tone === 'danger') return 'chip-rust';
		if (m.tone === 'warn') return 'chip-orange';
		return 'chip-fill';
	}

	function applyFilter(patch: Record<string, string | null>) {
		const params = new URLSearchParams($page.url.searchParams);
		for (const [k, v] of Object.entries(patch)) {
			if (!v) params.delete(k);
			else params.set(k, v);
		}
		params.delete('cursor');
		const qs = params.toString();
		goto(`/e/${entity.id}${qs ? `?${qs}` : ''}`, { keepFocus: true });
	}

	const tenYearsAgo = $derived.by(() => {
		const d = new Date();
		d.setUTCFullYear(d.getUTCFullYear() - 10);
		return d.toISOString().slice(0, 10);
	});

	const isLast10 = $derived(Boolean(data.filters.since));

	const polParties = $derived.by(() => {
		const bp = data.political?.by_party ?? {};
		const entries = Object.entries(bp)
			.filter(([, amt]) => amt > 0)
			.sort((a, b) => b[1] - a[1]);
		const total = entries.reduce((acc, [, a]) => acc + a, 0);
		const labels: Record<string, string> = {
			REP: 'Republican Party',
			DEM: 'Democratic Party',
			IND: 'Independent / Other'
		};
		return entries.map(([code, amt]) => ({
			label: labels[code] || code,
			amount: amt,
			pct: total > 0 ? Math.round((amt / total) * 100) : 0
		}));
	});

	const metaBits = $derived.by(() => {
		const bits: string[] = [];
		if (subsidiaries.length > 0) {
			bits.push(`${subsidiaries.length}${subNextCursor ? '+' : ''} subsidiaries & brands`);
		}
		if (entity.is_public === true) bits.push('Public company');
		else if (entity.is_public === false) bits.push('Private company');
		if (entity.revenue_usd) {
			bits.push(
				`Revenue ${formatUSD(entity.revenue_usd)}${entity.revenue_year ? ` (${entity.revenue_year})` : ''}`
			);
		}
		if (entity.employees) {
			bits.push(`${entity.employees.toLocaleString('en-US')} employees`);
		}
		return bits;
	});
</script>

<svelte:head>
	<title>{entity.name} · corpoethics</title>
</svelte:head>

<main class="wrap entity-main">
	<section class="entity-head">
		<div class="badge-row">
			<span class="chip chip-ink">{formatKind(entity.kind)}</span>
			{#if isUltimate}
				<span class="chip chip-fill">Ultimate parent</span>
			{/if}
			{#each data.categories.slice(0, 3) as cat (cat.code)}
				<span class="chip chip-fill">{cat.name}</span>
			{/each}
			{#if entity.country}
				<span class="chip chip-fill">{entity.country}</span>
			{/if}
		</div>
		<h1 class="display entity-h1">{entity.name}</h1>
		{#if metaBits.length > 0}
			<p class="entity-meta">{metaBits.join(' · ')}</p>
		{/if}
		{#if entity.description}
			<p class="entity-desc">{entity.description}</p>
		{/if}
	</section>

	<div class="entity-grid">
		<!-- Main column -->
		<div class="main-col">
			<!-- Ownership -->
			<section class="sec">
				<h2 class="display sec-h2">Ownership</h2>
				<div class="card-shadow own-card">
					{#if data.hasConflict}
						<div class="conflict-banner">
							Sources disagree on part of this ownership chain. The higher-priority filing is used
							while a person reviews the conflict.
						</div>
					{/if}

					<!-- Upward lineage chain -->
					{#if data.lineage.length > 0}
						<div class="own-subhead">Owned by</div>
						<ol class="lineage-list">
							<li class="lin-step self">
								<span class="lin-pill current">{entity.name}</span>
								<span class="lin-meta">{formatKind(entity.kind)}</span>
							</li>
							{#each data.lineage as step (step.id + '-' + step.depth)}
								<li class="lin-step">
									<span class="lin-arrow" aria-hidden="true">↳</span>
									<a href="/e/{step.id}" class="lin-pill">{step.name}</a>
									<span class="lin-meta">
										{step.relation.replace('_', ' ')}
										{#if step.stake_pct != null}
											· {Math.round(step.stake_pct)}%
										{/if}
										{#if step.since}
											· since {step.since.slice(0, 4)}
										{/if}
										{#if step.sources?.length}
											· {step.sources.map(humanizeSource).join(', ')}
										{/if}
										{#if step.conflict}
											· <strong>conflict flagged</strong>
										{/if}
									</span>
								</li>
							{/each}
						</ol>
					{:else}
						<div class="own-root-row">
							<span class="lin-pill current">{entity.name}</span>
							<span class="lin-meta">Top of ownership chain</span>
						</div>
					{/if}

					<!-- Minority owners -->
					{#if data.minorityOwners.length > 0}
						<div class="minority-box">
							{#each data.minorityOwners as m (m.id)}
								<div class="minority-line">
									Partly owned by <a href="/e/{m.id}">{m.name}</a>
									{#if m.stake_pct != null}
										({Math.round(m.stake_pct)}%, not counted in scores)
									{:else}
										(minority stake, not counted in scores)
									{/if}
								</div>
							{/each}
						</div>
					{/if}

					<!-- Controlled descendants -->
					{#if subsidiaries.length > 0}
						<div class="subs-block">
							<div class="subs-header">
								<span class="own-subhead">Subsidiaries and brands</span>
								<span class="subs-count">
									Showing {visibleSubsidiaries.length}{#if subNextCursor && !subFilter}+{:else if subsCollapsed} of {subsidiaries.length}{/if}
								</span>
							</div>

							{#if subsidiaries.length > 12}
								<input
									type="search"
									bind:value={subFilter}
									placeholder="Filter loaded subsidiaries & brands…"
									aria-label="Filter subsidiaries and brands"
									class="subs-filter"
								/>
							{/if}

							{#if visibleSubsidiaries.length === 0}
								<p class="subs-empty">No loaded subsidiaries match “{subFilter}”.</p>
							{:else}
								<div class="subs-pills">
									{#each visibleSubsidiaries as sub (sub.id)}
										<a href="/e/{sub.id}" class="sub-pill">
											<span class="sub-name">{sub.name}</span>
											{#if sub.kind && sub.kind !== 'company'}
												<span class="sub-kind">{sub.kind}</span>
											{/if}
										</a>
									{/each}
								</div>
							{/if}

							{#if subNextCursor || subsidiaries.length > initialSubCount}
								<div class="subs-actions">
									{#if subsCollapsed || subNextCursor}
										<button
											type="button"
											class="subs-more-btn"
											disabled={loadingMoreSubs}
											onclick={loadMoreSubsidiaries}
										>
											{#if loadingMoreSubs}
												Loading more…
											{:else if subsCollapsed}
												Show all {subsidiaries.length} loaded
											{:else}
												Show more subsidiaries
												<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
													<path d="M6 9l6 6 6-6" />
												</svg>
											{/if}
										</button>
									{/if}
									{#if !subsCollapsed && subsidiaries.length > initialSubCount}
										<button
											type="button"
											class="subs-collapse-btn"
											onclick={() => (subsCollapsed = true)}
										>
											Show fewer
										</button>
									{/if}
								</div>
							{/if}
						</div>
					{/if}
				</div>
			</section>

			<!-- Incidents -->
			<section class="sec">
				<h2 class="display sec-h2">Incidents</h2>

				<div class="filter-bar">
					<div class="issue-dropdown" bind:this={issueMenuWrap}>
						<button
							type="button"
							class="issue-trigger"
							class:active={Boolean(issueFilter)}
							aria-haspopup="listbox"
							aria-expanded={issueMenuOpen}
							onclick={() => (issueMenuOpen = !issueMenuOpen)}
						>
							<span class="issue-prefix">Issue:</span>
							<span class="issue-val">{activeIssueLabel}</span>
							<svg
								width="14"
								height="14"
								viewBox="0 0 24 24"
								fill="none"
								stroke="currentColor"
								stroke-width="2.5"
								stroke-linecap="round"
								stroke-linejoin="round"
								aria-hidden="true"
								class="chev"
								class:open={issueMenuOpen}
							>
								<path d="M6 9l6 6 6-6" />
							</svg>
						</button>

						{#if issueMenuOpen}
							<div role="listbox" aria-label="Filter incidents by issue" class="issue-popover">
								<button
									type="button"
									role="option"
									aria-selected={issueFilter === ''}
									class="issue-opt"
									class:selected={issueFilter === ''}
									onclick={() => pickIssue('')}
								>
									<span class="opt-check" aria-hidden="true">
										{#if issueFilter === ''}✓{/if}
									</span>
									<span>All issues</span>
								</button>

								{#each groupedIssues as grp (grp.group)}
									{#if grp.group}
										<div class="issue-group-label">{grp.group}</div>
									{/if}
									{#each grp.items as iss (iss.code)}
										<button
											type="button"
											role="option"
											aria-selected={issueFilter === iss.code}
											class="issue-opt"
											class:selected={issueFilter === iss.code}
											onclick={() => pickIssue(iss.code)}
										>
											<span class="opt-check" aria-hidden="true">
												{#if issueFilter === iss.code}✓{/if}
											</span>
											<span>{iss.name}</span>
										</button>
									{/each}
								{/each}
							</div>
						{/if}
					</div>

					<button
						type="button"
						class="filter-pill"
						class:active={data.filters.scope === 'group'}
						onclick={() => applyFilter({ scope: 'group' })}
					>
						Whole group
					</button>
					<button
						type="button"
						class="filter-pill"
						class:active={data.filters.scope === 'own'}
						onclick={() => applyFilter({ scope: 'own' })}
					>
						This company only
					</button>
					<button
						type="button"
						class="filter-pill"
						class:active={isLast10}
						onclick={() => applyFilter({ since: isLast10 ? null : tenYearsAgo })}
					>
						Last 10 years
					</button>
				</div>

				<div class="card-shadow table-wrap">
					{#if data.incidents.length === 0}
						<div class="empty-inc">No matching enforcement incidents on file.</div>
					{:else}
						<table>
							<thead>
								<tr>
									<th>Date</th>
									<th>What happened</th>
									<th>Status</th>
									<th class="num">Penalty</th>
									<th>Source</th>
								</tr>
							</thead>
							<tbody>
								{#each data.incidents as inc (inc.id)}
									{@const sm = statusMeta(inc.status)}
									<tr>
										<td class="inc-date">{formatShortDate(inc.announced_on)}</td>
										<td>
											<div class="inc-title">{inc.title}</div>
											<div class="inc-sub">
												{[
													inc.agency || humanizeSource(inc.source || ''),
													(inc.issues ?? []).map(issueName).join(', ')
												]
													.filter(Boolean)
													.join(' · ')}
											</div>
										</td>
										<td>
											<span class="chip {chipToneClass(inc.status)}">{sm.label}</span>
										</td>
										<td class="num">{inc.penalty_usd ? formatUSD(inc.penalty_usd) : '—'}</td>
										<td>
											{#if inc.evidence?.[0]?.url}
												<a
													href={inc.evidence[0].url}
													target="_blank"
													rel="noopener noreferrer"
												>
													{humanizeSource(inc.source || 'Source')}
												</a>
											{:else}
												{humanizeSource(inc.source || '—')}
											{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					{/if}
				</div>

				{#if data.incNextCursor}
					<div>
						<button
							type="button"
							class="btn btn-secondary btn-sm"
							onclick={() => {
								const params = new URLSearchParams($page.url.searchParams);
								params.set('cursor', data.incNextCursor || '');
								goto(`/e/${entity.id}?${params.toString()}`);
							}}
						>
							Next page of incidents →
						</button>
					</div>
				{/if}
			</section>
		</div>

		<!-- Sidebar -->
		<aside class="side-col">
			<!-- Scores by issue (strictly omits coverage: none) -->
			{#if coveredScores.length > 0}
				<section class="card-shadow side-card">
					<h2 class="display side-h2">Scores by issue</h2>
					<p class="side-sub">0–100 within its industry, higher is cleaner.</p>
					<div class="score-rows">
						{#each coveredScores as s (s.issue)}
							<div class="score-row">
								<span class="score-name">{issueName(s.issue)}</span>
								<span class="score-num" style="color: {scoreColor(s.score ?? 0)}">
									{Math.round(s.score ?? 0)}
								</span>
							</div>
						{/each}
					</div>
				</section>
			{/if}

			<!-- Political spending -->
			{#if data.political && (polParties.length > 0 || (data.political.lobbying_total_usd ?? 0) > 0)}
				<section class="card-shadow side-card">
					<h2 class="display side-h2">Political spending</h2>
					<p class="side-sub">
						Corporate PAC contributions{data.political.cycle ? `, ${data.political.cycle} cycle` : ''} (FEC).
					</p>
					{#each polParties as p (p.label)}
						<div class="pol-bar-block">
							<div class="pol-bar-row">
								<span>{p.label}</span>
								<strong>{formatUSD(p.amount)}</strong>
							</div>
							<div class="pol-track" aria-hidden="true">
								<div class="pol-fill" style="width: {Math.max(3, p.pct)}%"></div>
							</div>
						</div>
					{/each}
					{#if (data.political.lobbying_total_usd ?? 0) > 0}
						<div class="lobby-note">
							Lobbying: {formatUSD(data.political.lobbying_total_usd)} (Senate LDA)
						</div>
					{/if}
				</section>
			{/if}

			<!-- Positive signals -->
			{#if data.positiveSignals.length > 0}
				<section class="card-shadow side-card">
					<h2 class="display side-h2">Certifications &amp; ratings</h2>
					<p class="side-sub">Reported separately — never netted against harms.</p>
					{#each data.positiveSignals as sig (sig.source + '-' + sig.metric)}
						<div class="score-row">
							<span class="score-name">
								{humanizeSource(sig.source)} · {formatSignalMetric(sig.metric)}
							</span>
							<span class="score-num">
								{formatSignalValue(sig.metric, sig.value)}
							</span>
						</div>
					{/each}
				</section>
			{/if}

			{#if entity.corrected_on}
				<p class="corrected-note">Last human correction: {formatFullDate(entity.corrected_on)}</p>
			{/if}

			<button type="button" class="report-err-link" onclick={() => (errorModalOpen = true)}>
				Report an error on this page
			</button>
		</aside>
	</div>
</main>

<ReportErrorModal
	targetKind="entity"
	targetId={entity.id}
	targetLabel={entity.name}
	open={errorModalOpen}
	onClose={() => (errorModalOpen = false)}
/>

<style>
	.entity-main {
		padding-top: 36px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 32px;
	}

	.entity-head {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.badge-row {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.entity-h1 {
		font-size: clamp(34px, 4.5vw, 48px);
		line-height: 1.05;
	}

	.entity-meta {
		font-size: 15px;
		color: var(--muted);
	}

	.entity-desc {
		font-size: 16px;
		color: var(--ink-2);
		max-width: 720px;
	}

	.entity-grid {
		display: flex;
		flex-wrap: wrap;
		gap: 32px;
		align-items: flex-start;
	}

	.main-col {
		flex: 999 1 600px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 32px;
	}

	.side-col {
		flex: 1 1 300px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 24px;
	}

	.sec {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.sec-h2 {
		font-size: 24px;
	}

	/* Ownership card */
	.own-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.conflict-banner {
		padding: 10px 14px;
		border-radius: 10px;
		background: var(--orange-soft);
		color: var(--orange);
		font-size: 13px;
		font-weight: 600;
	}

	.own-subhead {
		font-size: 12px;
		font-weight: 700;
		letter-spacing: 0.6px;
		text-transform: uppercase;
		color: var(--muted);
	}

	.lineage-list {
		list-style: none;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.lin-step {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.lin-arrow {
		color: var(--control);
		margin-left: 8px;
	}

	.lin-pill {
		font-size: 14px;
		font-weight: 600;
		padding: 5px 12px;
		border-radius: 8px;
		background: var(--fill);
		text-decoration: none;
	}

	.lin-pill.current {
		background: var(--ink);
		color: var(--card);
	}

	.lin-meta {
		font-size: 13px;
		color: var(--muted);
	}

	.own-root-row {
		display: flex;
		align-items: center;
		gap: 10px;
	}

	.minority-box {
		border-top: 1px solid var(--fill);
		padding-top: 10px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.minority-line {
		font-size: 13px;
		color: var(--muted);
	}

	.subs-block {
		border-top: 1px solid var(--fill);
		padding-top: 16px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.subs-header {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 12px;
	}

	.subs-count {
		font-size: 12px;
		font-weight: 600;
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}

	.subs-filter {
		width: 100%;
		max-width: 340px;
		height: 40px;
		padding: 0 12px;
		border-radius: 10px;
		border: 1.5px solid var(--line);
		background: var(--paper);
		font-size: 14px;
		color: var(--ink);
	}

	.subs-filter:focus {
		border-color: var(--ink);
	}

	.subs-empty {
		font-size: 13px;
		color: var(--muted);
	}

	.subs-pills {
		display: flex;
		flex-wrap: wrap;
		gap: 7px;
	}

	.sub-pill {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		font-weight: 500;
		padding: 6px 12px;
		border-radius: 999px;
		border: 1px solid var(--line);
		background: var(--paper);
		text-decoration: none;
		transition: background-color 120ms ease, border-color 120ms ease;
	}

	.sub-pill:hover {
		background: var(--selected-soft);
		border-color: var(--ink);
		color: var(--ink);
	}

	.sub-kind {
		font-size: 10px;
		font-weight: 700;
		letter-spacing: 0.4px;
		text-transform: uppercase;
		padding: 1px 6px;
		border-radius: 999px;
		background: var(--olive-soft);
		color: var(--olive-ink);
	}

	.subs-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px;
		padding-top: 4px;
	}

	.subs-more-btn {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: 44px;
		padding: 0 18px;
		border-radius: 999px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		font-size: 14px;
		font-weight: 600;
		box-shadow: 2px 2px 0 var(--mustard);
		transition: background-color 120ms ease, transform 100ms ease;
	}

	.subs-more-btn:hover:not(:disabled) {
		background: var(--selected-soft);
	}

	.subs-more-btn:active:not(:disabled) {
		transform: translate(1px, 1px);
	}

	.subs-more-btn:disabled {
		opacity: 0.6;
		cursor: wait;
	}

	.subs-collapse-btn {
		min-height: 44px;
		padding: 0 12px;
		border: none;
		background: transparent;
		color: var(--muted);
		font-size: 13px;
		font-weight: 600;
		text-decoration: underline;
	}

	.subs-collapse-btn:hover {
		color: var(--ink);
	}

	/* Incidents */
	.filter-bar {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		align-items: center;
	}

	.issue-dropdown {
		position: relative;
	}

	.issue-trigger {
		height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 13px;
		font-weight: 600;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		max-width: 280px;
	}

	.issue-trigger:hover {
		border-color: var(--ink);
		background: var(--selected-soft);
	}

	.issue-trigger.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.issue-trigger.active .issue-prefix {
		color: var(--line);
	}

	.issue-prefix {
		color: var(--muted);
		font-weight: 500;
		flex: none;
	}

	.issue-val {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.chev {
		flex: none;
		transition: transform 150ms ease;
	}

	.chev.open {
		transform: rotate(180deg);
	}

	.issue-popover {
		position: absolute;
		left: 0;
		top: calc(100% + 6px);
		z-index: 30;
		min-width: 260px;
		max-width: min(320px, calc(100vw - 32px));
		max-height: 340px;
		overflow-y: auto;
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 14px;
		box-shadow: 4px 4px 0 var(--ink);
		padding: 6px;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.issue-group-label {
		padding: 8px 10px 4px;
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.6px;
		text-transform: uppercase;
		color: var(--muted);
	}

	.issue-opt {
		min-height: 38px;
		padding: 6px 10px;
		border: none;
		border-radius: 8px;
		background: transparent;
		color: var(--ink);
		font-size: 14px;
		font-weight: 500;
		text-align: left;
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.issue-opt:hover {
		background: var(--selected-soft);
	}

	.issue-opt.selected {
		background: var(--selected-soft);
		font-weight: 600;
	}

	.opt-check {
		width: 16px;
		font-size: 13px;
		font-weight: 700;
		color: var(--orange);
		flex: none;
		text-align: center;
	}

	.filter-pill {
		height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 13px;
		font-weight: 600;
	}

	.filter-pill.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.table-wrap {
		overflow-x: auto;
	}

	.empty-inc {
		padding: 24px;
		font-size: 14px;
		color: var(--muted);
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		min-width: 600px;
	}

	thead tr {
		text-align: left;
		color: var(--muted);
		font-size: 12px;
	}

	th,
	td {
		padding: 12px 14px;
		vertical-align: top;
	}

	tbody tr {
		border-top: 1px solid var(--fill);
	}

	.num {
		text-align: right;
		white-space: nowrap;
	}

	.inc-date {
		white-space: nowrap;
		color: var(--muted);
	}

	.inc-title {
		font-weight: 500;
	}

	.inc-sub {
		font-size: 12px;
		color: var(--muted);
		margin-top: 2px;
	}

	/* Sidebar */
	.side-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.side-h2 {
		font-size: 20px;
	}

	.side-sub {
		font-size: 13px;
		color: var(--muted);
	}

	.score-rows {
		display: flex;
		flex-direction: column;
	}

	.score-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 8px 0;
		border-top: 1px solid var(--fill);
	}

	.score-name {
		font-size: 14px;
	}

	.score-num {
		font-size: 14px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}

	.pol-bar-block {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.pol-bar-row {
		display: flex;
		justify-content: space-between;
		font-size: 14px;
	}

	.pol-track {
		height: 10px;
		border-radius: 5px;
		background: var(--fill);
		overflow: hidden;
	}

	.pol-fill {
		height: 100%;
		border-radius: 5px;
		background: var(--muted);
	}

	.lobby-note {
		font-size: 13px;
		color: var(--muted);
	}

	.corrected-note {
		font-size: 13px;
		color: var(--muted);
	}

	.report-err-link {
		align-self: flex-start;
		background: none;
		border: none;
		padding: 6px 0;
		font-size: 14px;
		font-weight: 600;
		color: var(--ink);
		text-decoration: underline;
	}

	.report-err-link:hover {
		color: var(--orange);
	}
</style>
