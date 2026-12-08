<script lang="ts">
	import Header from '$lib/components/Header.svelte';
	import StatusChip from '$lib/components/StatusChip.svelte';
	import PoliticalChart from '$lib/components/PoliticalChart.svelte';
	import ReportErrorModal from '$lib/components/ReportErrorModal.svelte';
	import {
		formatKind,
		formatShortDate,
		formatUSD,
		humanizeIssue,
		humanizeSource,
		scoreTone
	} from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	let entity = $derived(data.entity);
	let isUltimate = $derived(data.ultimateParentId === entity.id);

	let errorModalOpen = $state(false);
	let errorTargetKind = $state<'entity' | 'incident'>('entity');
	let errorTargetId = $state('');
	let errorTargetLabel = $state('');

	function openError(kind: 'entity' | 'incident', id: string, label: string) {
		errorTargetKind = kind;
		errorTargetId = id;
		errorTargetLabel = label;
		errorModalOpen = true;
	}

	let tenYearsAgo = $derived.by(() => {
		const d = new Date();
		d.setUTCFullYear(d.getUTCFullYear() - 10);
		return d.toISOString().slice(0, 10);
	});

	let lobbyingTotal = $derived.by(() => {
		const lob = data.political?.lobbying_by_issue ?? {};
		return Object.values(lob).reduce((acc, v) => acc + (v ?? 0), 0);
	});

	let leafIssues = $derived(data.issues.filter((i) => i.parent_code && i.polarity !== 'directional'));

	function filterUrl(overrides: Record<string, string | null>): string {
		const params = new URLSearchParams();
		const base: Record<string, string> = {
			scope: data.filters.scope,
			issue: data.filters.issue,
			status: data.filters.status,
			since: data.filters.since
		};
		for (const [k, v] of Object.entries(overrides)) {
			if (v === null || v === '') delete base[k];
			else base[k] = v;
		}
		for (const [k, v] of Object.entries(base)) {
			if (v && !(k === 'scope' && v === 'group')) params.set(k, v);
		}
		const qs = params.toString();
		return qs ? `/e/${entity.id}?${qs}` : `/e/${entity.id}`;
	}

	function scoreColorVar(score: number | null | undefined): string {
		const t = scoreTone(score);
		if (t === 'low') return 'var(--warn)';
		if (t === 'high') return 'var(--accent)';
		if (t === 'mid') return 'var(--ink)';
		return 'var(--ink-muted)';
	}
</script>

<svelte:head>
	<title>{entity.name} — Corpoethics</title>
	<meta
		name="description"
		content={`Ownership chain, public enforcement records, and per-issue scores for ${entity.name}.`}
	/>
</svelte:head>

<Header active="entity" />

<main id="main-content" class="container entity-main">
	<section class="entity-header">
		<div class="pill-row">
			<span class="chip chip-dark">{formatKind(entity.kind)}</span>
			{#if isUltimate}
				<span class="chip chip-neutral">Ultimate parent</span>
			{/if}
			{#if entity.industry_code}
				<span class="chip chip-neutral">NAICS {entity.industry_code}</span>
			{/if}
			{#if entity.country}
				<span class="chip chip-neutral">{entity.country}</span>
			{/if}
			{#if entity.corrected_on}
				<span class="chip chip-strong">Corrected on {entity.corrected_on}</span>
			{/if}
		</div>

		<h1>{entity.name}</h1>

		<p class="meta-line">
			{[
				entity.is_public === true
					? 'Public company'
					: entity.is_public === false
						? 'Private company'
						: null,
				entity.revenue_usd ? `Revenue ${formatUSD(entity.revenue_usd)}` : null,
				entity.employees ? `${entity.employees.toLocaleString('en-US')} employees` : null,
				data.subsidiaries.length > 0 ? `${data.subsidiaries.length}+ subsidiaries & brands` : null
			]
				.filter(Boolean)
				.join(' · ') || 'Public corporate profile'}
			{#if entity.website}
				· <a href={entity.website} target="_blank" rel="noopener noreferrer">{entity.website}</a>
			{/if}
		</p>
		{#if entity.description}
			<p class="entity-desc">{entity.description}</p>
		{/if}
	</section>

	<div class="two-col">
		<div class="main-col">
			<!-- Ownership -->
			<section class="section-stack" id="ownership">
				<h2>Ownership</h2>
				<div class="card tree-card">
					{#if data.hasConflict}
						<div class="conflict-banner">
							Sources disagree on part of this ownership chain. The highest-authority source is
							shown while a reviewer resolves the conflict.
						</div>
					{/if}

					{#if data.lineage.length > 0}
						<div class="lineage-tree">
							{#each data.lineage.slice().reverse() as step, idx (step.id + '-' + idx)}
								<div class="tree-node" style="margin-left: {Math.min(idx, 6) * 18}px">
									{#if step.id === entity.id}
										<span class="node-current">{step.name}</span>
									{:else}
										<a href="/e/{step.id}" class="node-link">{step.name}</a>
									{/if}
									<span class="node-meta">
										{[
											step.relation.replace('_', ' '),
											step.stake_pct ? `${step.stake_pct}%` : null,
											step.since ? `since ${step.since.slice(0, 4)}` : null,
											step.sources?.length
												? step.sources.map(humanizeSource).join(', ')
												: null
										]
											.filter(Boolean)
											.join(' · ')}
									</span>
								</div>
							{/each}
						</div>
					{:else}
						<div class="tree-node">
							<span class="node-current">{entity.name}</span>
							<span class="node-meta">Independent / no parent company on record</span>
						</div>
					{/if}

					{#if data.minorityOwners.length > 0}
						<div class="minority-note">
							Minority stakes (not counted in scores):
							{data.minorityOwners
								.map((m) => `${m.name}${m.stake_pct ? ` (${m.stake_pct}%)` : ''}`)
								.join(', ')}
						</div>
					{/if}

					{#if data.subsidiaries.length > 0}
						<div class="subs-block">
							<div class="micro-label">Subsidiaries & brands</div>
							<div class="subs-pills">
								{#each data.subsidiaries as sub (sub.id)}
									<a href="/e/{sub.id}" class="sub-pill">
										{sub.name}
										{#if sub.kind && sub.kind !== 'company'}
											<span class="sub-kind">{sub.kind}</span>
										{/if}
									</a>
								{/each}
							</div>
							{#if data.subNextCursor}
								<a
									href={filterUrl({ sub_cursor: data.subNextCursor })}
									class="btn btn-outline show-more-btn"
								>
									Load more subsidiaries & brands
								</a>
							{/if}
						</div>
					{/if}
				</div>
			</section>

			<!-- Incidents -->
			<section class="section-stack" id="incidents">
				<h2>Incidents</h2>
				<form method="GET" action="/e/{entity.id}" class="filter-bar">
					<input type="hidden" name="scope" value={data.filters.scope} />
					{#if data.filters.since}
						<input type="hidden" name="since" value={data.filters.since} />
					{/if}
					<label for="filter-issue" class="filter-label">Issue</label>
					<select id="filter-issue" name="issue" class="filter-select" value={data.filters.issue}>
						<option value="">All issues</option>
						{#each leafIssues as iss (iss.code)}
							<option value={iss.code}>{iss.name || humanizeIssue(iss.code)}</option>
						{/each}
					</select>

					<label for="filter-status" class="sr-only">Status</label>
					<select id="filter-status" name="status" class="filter-select" value={data.filters.status}>
						<option value="">All statuses</option>
						<option value="adjudicated">Found liable</option>
						<option value="admitted">Pleaded guilty</option>
						<option value="settled">Settled</option>
						<option value="charged">Charged</option>
						<option value="allegation">Alleged</option>
						<option value="dismissed">Dismissed</option>
					</select>

					<button type="submit" class="btn btn-outline">Apply</button>

					<a
						href={filterUrl({ scope: 'group', cursor: null })}
						class="toggle-pill"
						class:active={data.filters.scope === 'group'}
					>
						Whole group
					</a>
					<a
						href={filterUrl({ scope: 'own', cursor: null })}
						class="toggle-pill"
						class:active={data.filters.scope === 'own'}
					>
						This company only
					</a>
					<a
						href={filterUrl({
							since: data.filters.since ? null : tenYearsAgo,
							cursor: null
						})}
						class="toggle-pill"
						class:active={Boolean(data.filters.since)}
					>
						Last 10 years
					</a>
				</form>

				<div class="card table-wrap">
					{#if data.incidents.length === 0}
						<p class="empty-incidents">No matching public incidents on record for this filter.</p>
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
									<tr>
										<td class="nowrap muted">{formatShortDate(inc.announced_on)}</td>
										<td>
											<div class="inc-title">{inc.title}</div>
											<div class="inc-sub">
												{[
													inc.parties?.[0]?.raw_name,
													(inc.issues ?? []).map(humanizeIssue).join(', ')
												]
													.filter(Boolean)
													.join(' · ')}
											</div>
											{#if inc.corrected_on}
												<div class="inc-corrected">Corrected on {inc.corrected_on}</div>
											{/if}
											<button
												type="button"
												class="inline-flag"
												onclick={() => openError('incident', inc.id, inc.title)}
											>
												Report an error
											</button>
										</td>
										<td><StatusChip status={inc.status} /></td>
										<td class="num nowrap">{formatUSD(inc.penalty_usd)}</td>
										<td class="nowrap">
											{#if inc.evidence?.[0]?.url}
												<a href={inc.evidence[0].url} target="_blank" rel="noopener noreferrer">
													{humanizeSource(inc.source ?? 'Source')}
												</a>
											{:else}
												{humanizeSource(inc.source ?? '')}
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
						<a href={filterUrl({ cursor: data.incNextCursor })} class="btn btn-outline">
							Next page of incidents →
						</a>
					</div>
				{/if}
			</section>
		</div>

		<!-- Sidebar -->
		<aside class="side-col">
			<section class="card side-card">
				<h2>Scores by issue</h2>
				<p class="side-sub">0–100 within its industry, higher is cleaner.</p>
				<div class="score-rows">
					{#if data.scores.length === 0}
						<p class="side-sub">Not enough data yet for this entity.</p>
					{:else}
						{#each data.scores as s (s.issue)}
							<div class="score-row">
								<span class="score-issue">{humanizeIssue(s.issue)}</span>
								<span class="score-val" style="color: {scoreColorVar(s.score)}">
									{#if s.coverage === 'none' || s.score == null}
										Not enough data
									{:else}
										{Math.round(s.score)}
									{/if}
								</span>
							</div>
						{/each}
					{/if}
				</div>
			</section>

			<section class="card side-card">
				<h2>Political spending</h2>
				<p class="side-sub">
					Corporate PAC contributions{data.political?.cycle ? `, ${data.political.cycle} cycle` : ''}
					(FEC). Reported factually, never scored.
				</p>
				<PoliticalChart
					byParty={data.political?.by_party ?? {}}
					cycle={data.political?.cycle}
					{lobbyingTotal}
				/>
			</section>

			{#if data.positiveSignals.length > 0}
				<section class="card side-card">
					<h2>Certifications & ratings</h2>
					<p class="side-sub">Shown separately and never used to offset enforcement harms.</p>
					{#each data.positiveSignals as sig (sig.source + sig.metric)}
						<div class="score-row">
							<span>{sig.metric} ({humanizeSource(sig.source)})</span>
							<strong>{sig.value ?? 'Yes'}</strong>
						</div>
					{/each}
				</section>
			{/if}

			<button
				type="button"
				class="text-flag"
				onclick={() => openError('entity', entity.id, entity.name)}
			>
				Report an error on this page
			</button>
		</aside>
	</div>
</main>

<ReportErrorModal
	open={errorModalOpen}
	targetKind={errorTargetKind}
	targetId={errorTargetId}
	targetLabel={errorTargetLabel}
	onClose={() => (errorModalOpen = false)}
/>

<style>
	.entity-main {
		padding-top: 36px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 28px;
	}

	.entity-header {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.pill-row {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.entity-header h1 {
		font-size: clamp(32px, 5vw, 48px);
		letter-spacing: -1px;
		line-height: 1.05;
	}

	.meta-line {
		font-size: 15px;
		color: var(--ink-muted);
	}

	.entity-desc {
		font-size: 15px;
		color: var(--ink-secondary);
		max-width: 720px;
	}

	.two-col {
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
		display: flex;
		flex-direction: column;
		gap: 20px;
	}

	.section-stack {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.section-stack h2 {
		font-size: 24px;
	}

	.tree-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.conflict-banner {
		padding: 10px 14px;
		border-radius: 10px;
		background: var(--warn-tint);
		border: 1px solid var(--warn-border);
		color: var(--warn-ink);
		font-size: 13px;
	}

	.lineage-tree {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.tree-node {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.node-current {
		font-size: 15px;
		font-weight: 700;
		padding: 6px 12px;
		border-radius: 8px;
		background: var(--invert-bg);
		color: var(--invert-fg);
	}

	.node-link {
		font-size: 15px;
		font-weight: 600;
		padding: 5px 10px;
		border-radius: 8px;
		background: var(--bg-pill);
		color: var(--ink);
		text-decoration: none;
	}

	.node-link:hover {
		background: var(--accent-soft);
		color: var(--accent-ink);
	}

	.node-meta {
		font-size: 12px;
		color: var(--ink-muted);
	}

	.minority-note {
		font-size: 13px;
		color: var(--ink-muted);
		padding-top: 8px;
		border-top: 1px solid var(--divider);
	}

	.subs-block {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding-top: 12px;
		border-top: 1px solid var(--divider);
	}

	.micro-label {
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 0.4px;
		text-transform: uppercase;
		color: var(--ink-muted);
	}

	.subs-pills {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.sub-pill {
		font-size: 13px;
		padding: 5px 11px;
		border-radius: var(--radius-pill);
		border: 1px solid var(--border);
		color: var(--ink);
		text-decoration: none;
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.sub-pill:hover {
		border-color: var(--accent);
		background: var(--accent-tint);
	}

	.sub-kind {
		font-size: 11px;
		color: var(--ink-muted);
	}

	.show-more-btn {
		align-self: flex-start;
	}

	.filter-bar {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		align-items: center;
	}

	.filter-label {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.filter-select {
		height: 44px;
		border-radius: 10px;
		border: 1px solid var(--border-strong);
		background: var(--surface);
		padding: 0 10px;
		font-size: 14px;
	}

	.toggle-pill {
		height: 44px;
		padding: 0 14px;
		border-radius: var(--radius-pill);
		border: 1px solid var(--border-strong);
		background: var(--surface);
		font-size: 13px;
		font-weight: 500;
		color: var(--ink);
		text-decoration: none;
		display: inline-flex;
		align-items: center;
	}

	.toggle-pill.active {
		background: var(--invert-bg);
		border-color: var(--invert-bg);
		color: var(--invert-fg);
	}

	.table-wrap {
		overflow-x: auto;
	}

	.empty-incidents {
		padding: 24px;
		color: var(--ink-muted);
		font-size: 14px;
	}

	table {
		width: 100%;
		border-collapse: collapse;
		font-size: 14px;
		min-width: 600px;
	}

	th {
		text-align: left;
		color: var(--ink-muted);
		font-size: 12px;
		font-weight: 600;
		padding: 12px 12px;
	}

	th:first-child,
	td:first-child {
		padding-left: 16px;
	}

	th:last-child,
	td:last-child {
		padding-right: 16px;
	}

	td {
		padding: 12px;
		border-top: 1px solid var(--divider);
		vertical-align: top;
	}

	.num {
		text-align: right;
	}

	.nowrap {
		white-space: nowrap;
	}

	.muted {
		color: var(--ink-muted);
	}

	.inc-title {
		font-weight: 500;
	}

	.inc-sub {
		font-size: 12px;
		color: var(--ink-muted);
		margin-top: 2px;
	}

	.inc-corrected {
		font-size: 11px;
		color: var(--accent-ink);
		margin-top: 3px;
	}

	.inline-flag {
		border: none;
		background: transparent;
		padding: 4px 0 0;
		font-size: 12px;
		color: var(--ink-muted);
		text-decoration: underline;
	}

	.inline-flag:hover {
		color: var(--accent);
	}

	.side-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.side-card h2 {
		font-size: 20px;
	}

	.side-sub {
		font-size: 13px;
		color: var(--ink-muted);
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
		border-top: 1px solid var(--divider);
		font-size: 14px;
	}

	.score-val {
		font-weight: 600;
		white-space: nowrap;
	}

	.text-flag {
		align-self: flex-start;
		border: none;
		background: transparent;
		padding: 6px 0;
		font-size: 14px;
		color: var(--accent);
		text-decoration: underline;
	}
</style>
