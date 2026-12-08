<script lang="ts">
	import Header from '$lib/components/Header.svelte';
	import ScoreBarChart, { type BarRow } from '$lib/components/ScoreBarChart.svelte';
	import OwnershipChain, { type ChainNode } from '$lib/components/OwnershipChain.svelte';
	import StatusChip from '$lib/components/StatusChip.svelte';
	import ReportErrorModal from '$lib/components/ReportErrorModal.svelte';
	import {
		formatFullDate,
		formatShortDate,
		formatUSD,
		formatUsage,
		humanizeIssue,
		humanizeSource,
		scoreTone
	} from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	let report = $derived(data.report);
	let overall = $derived(report.overall);
	let summary = $derived(report.summary);

	let copied = $state(false);
	let errorModalOpen = $state(false);
	let errorTargetKind = $state<'report' | 'entity' | 'incident'>('report');
	let errorTargetId = $state('');
	let errorTargetLabel = $state('Your report');

	function openErrorModal(
		kind: 'report' | 'entity' | 'incident',
		id: string,
		label: string
	) {
		errorTargetKind = kind;
		errorTargetId = id;
		errorTargetLabel = label;
		errorModalOpen = true;
	}

	async function copyLink() {
		try {
			await navigator.clipboard.writeText(window.location.href);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			// Ignore if clipboard unavailable
		}
	}

	let coveragePct = $derived.by(() => {
		const uncovered = overall?.uncovered_weight_share ?? 1;
		return Math.max(0, Math.min(100, Math.round((1 - uncovered) * 100)));
	});

	let barRows = $derived.by((): BarRow[] => {
		const raw = overall?.by_issue ?? [];
		return raw
			.filter((b) => (b.weight ?? 0) > 0)
			.sort((a, b) => {
				if (a.score === null && b.score === null) return 0;
				if (a.score === null) return 1;
				if (b.score === null) return -1;
				return (a.score ?? 0) - (b.score ?? 0);
			})
			.map((b) => ({
				code: b.issue ?? '',
				label: humanizeIssue(b.issue ?? ''),
				score: b.score ?? null
			}));
	});

	let resolvedItems = $derived.by(() => {
		return (report.items ?? [])
			.filter((it) => !it.unresolved && it.entity)
			.slice()
			.sort((a, b) => {
				const sa = a.personal_score;
				const sb = b.personal_score;
				if (sa == null && sb == null) return 0;
				if (sa == null) return 1;
				if (sb == null) return -1;
				return sa - sb;
			});
	});

	let unresolvedItems = $derived((report.items ?? []).filter((it) => it.unresolved || !it.entity));

	let dealbreakerCards = $derived.by(() => {
		return resolvedItems
			.filter((it) => it.dealbreaker)
			.map((it) => {
				const hits = new Set(it.dealbreaker_issues ?? []);
				const inc =
					(it.top_incidents ?? []).find((x) => (x.issues ?? []).some((c) => hits.has(c))) ??
					(it.top_incidents ?? [])[0];
				const lineage = it.lineage ?? [];
				const parentName =
					lineage.length > 0 ? lineage[lineage.length - 1].name : it.entity?.name ?? it.raw_input;
				const issueLabel = humanizeIssue((it.dealbreaker_issues ?? [])[0] ?? '');
				const evidenceUrl = inc?.evidence?.[0]?.url ?? (it.entity?.id ? `/e/${it.entity.id}` : '#');
				return {
					productName: it.entity?.name ?? it.raw_input,
					parentName,
					issueLabel,
					incidentTitle: inc?.title ?? 'Serious resolved enforcement action',
					status: inc?.status ?? 'settled',
					year: inc?.announced_on ? new Date(inc.announced_on).getUTCFullYear() : null,
					evidenceUrl
				};
			});
	});

	function chainFor(it: (typeof resolvedItems)[number]): ChainNode[] {
		const nodes: ChainNode[] = [];
		const lineage = it.lineage ?? [];
		if (lineage.length > 0) {
			for (const step of lineage) {
				nodes.push({ id: step.id, name: step.name });
			}
		} else if (it.entity) {
			nodes.push({ id: it.entity.id, name: it.entity.name ?? it.raw_input });
		}
		return nodes;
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
	<title>
		{summary?.profile_type
			? `${summary.profile_type} · ${summary.alignment_band} — Corpoethics`
			: 'Your Corpoethics report'}
	</title>
</svelte:head>

<Header active="report" editHref="/quiz?edit={data.profileId}" onCopyLink={copyLink} {copied} />

<main id="main-content" class="container report-main">
	<!-- 1. Headline + Score Card -->
	<section class="hero-grid">
		<div class="hero-copy">
			<div class="eyebrow">Your profile type</div>
			<h1>
				{summary?.profile_type ?? 'Your Report'}
				{#if summary?.alignment_band}
					<span class="band">· {summary.alignment_band}</span>
				{/if}
			</h1>

			{#if summary?.sentences?.length}
				<div class="summary-lines">
					{#each summary.sentences as s, idx (idx)}
						<p class:muted-line={s.text.startsWith("We don't have enough data")}>
							{s.text}
						</p>
					{/each}
					{#if summary.politics_line}
						<p class="politics-line">{summary.politics_line.text}</p>
					{/if}
				</div>
			{/if}
		</div>

		<aside class="card score-card" aria-label="Overall score">
			<div class="score-caption">How well your purchases match your values</div>
			<div class="score-num-row">
				<div class="score-big" style="color: {scoreColorVar(overall?.personal_score)}">
					{overall?.personal_score != null ? Math.round(overall.personal_score) : '—'}
				</div>
				{#if overall?.personal_score != null}
					<div class="score-denom">/ 100</div>
				{/if}
			</div>

			<div class="coverage-block">
				<div class="coverage-head">
					<span class="cov-label">Data coverage</span>
					<span class="cov-val">{coveragePct}% of what you care about</span>
				</div>
				<svg
					class="cov-svg"
					viewBox="0 0 100 8"
					preserveAspectRatio="none"
					role="img"
					aria-label={`Data coverage: ${coveragePct}% of what you care about`}
				>
					<rect x="0" y="0" width="100" height="8" rx="4" fill="var(--border)" />
					{#if coveragePct > 0}
						<rect x="0" y="0" width={coveragePct} height="8" rx="4" fill="var(--accent)" />
					{/if}
				</svg>
			</div>
		</aside>
	</section>

	<!-- 2. Dealbreaker Callouts -->
	{#if dealbreakerCards.length > 0}
		<section class="dealbreaker-stack" aria-label="Dealbreakers">
			{#each dealbreakerCards as db (db.productName + db.incidentTitle)}
				<div class="dealbreaker-box">
					<svg
						width="24"
						height="24"
						viewBox="0 0 24 24"
						fill="none"
						stroke="var(--warn)"
						stroke-width="2"
						stroke-linecap="round"
						stroke-linejoin="round"
						aria-hidden="true"
						class="db-icon"
					>
						<path d="M12 3l10 18H2z" />
						<path d="M12 10v5M12 18h.01" />
					</svg>
					<div class="db-copy">
						<div class="db-title">
							{db.parentName} hits your {db.issueLabel} dealbreaker
						</div>
						<div class="db-detail">
							{db.incidentTitle} ({db.status}{db.year ? `, ${db.year}` : ''}).
							{#if db.parentName !== db.productName}
								{db.parentName} owns {db.productName}.
							{/if}
						</div>
					</div>
					<a
						href={db.evidenceUrl}
						target={db.evidenceUrl.startsWith('http') ? '_blank' : undefined}
						rel={db.evidenceUrl.startsWith('http') ? 'noopener noreferrer' : undefined}
						class="btn btn-warn-outline"
					>
						See the evidence
					</a>
				</div>
			{/each}
		</section>
	{/if}

	<!-- 3. Your values vs. your stuff -->
	{#if barRows.length > 0}
		<section class="section-stack" id="by-issue">
			<h2>Your values vs. your stuff</h2>
			<p class="section-sub">
				Score of the companies behind your products on each issue you weighted, 0–100, higher is
				cleaner. Weighted by how often you use each one.
			</p>
			<ScoreBarChart rows={barRows} />
		</section>
	{/if}

	<!-- 4. Product cards, lowest score first -->
	<section class="section-stack" id="products">
		<h2>Your products, lowest score first</h2>
		<div class="product-grid">
			{#each resolvedItems as item (item.raw_input + (item.entity?.id ?? ''))}
				{@const topIncs = (item.top_incidents ?? []).slice(0, 3)}
				{@const alts = (item.alternatives ?? []).slice(0, 3)}
				<article class="card product-card">
					<div class="prod-head">
						<div class="prod-title-col">
							<h3>
								{#if item.entity?.id}
									<a href="/e/{item.entity.id}" class="entity-link">
										{item.entity.name ?? item.raw_input}
									</a>
								{:else}
									{item.raw_input}
								{/if}
							</h3>
							<div class="prod-usage">{formatUsage(item.usage)}</div>
						</div>
						<div class="prod-score" style="color: {scoreColorVar(item.personal_score)}">
							{item.personal_score != null ? Math.round(item.personal_score) : '—'}
						</div>
					</div>

					<OwnershipChain nodes={chainFor(item)} />

					<div class="sub-section">
						<div class="micro-label">Top incidents</div>
						{#if topIncs.length === 0}
							<p class="clean-note">No enforcement incidents on record for your weighted issues.</p>
						{:else}
							{#each topIncs as inc (inc.id)}
								<div class="inc-row">
									<div class="inc-title">{inc.title}</div>
									<div class="inc-meta">
										<StatusChip status={inc.status} />
										<span>
											{[
												inc.agency || humanizeSource(inc.source ?? ''),
												formatShortDate(inc.announced_on),
												inc.penalty_usd ? formatUSD(inc.penalty_usd) : null
											]
												.filter(Boolean)
												.join(' · ')}
										</span>
										{#if inc.evidence?.[0]?.url}
											<a
												href={inc.evidence[0].url}
												target="_blank"
												rel="noopener noreferrer"
												class="src-link"
											>
												Source
											</a>
										{/if}
										{#if inc.corrected_on}
											<span class="corrected-tag">Corrected {inc.corrected_on}</span>
										{/if}
									</div>
									{#if inc.evidence?.[0]?.quote}
										<blockquote class="inc-quote">“{inc.evidence[0].quote}”</blockquote>
									{/if}
								</div>
							{/each}
						{/if}
					</div>

					{#if item.political && item.political.total_usd > 0 && item.political.to_opposed_parties_share != null}
						<div class="pol-fact">
							PAC spending ({item.political.cycle}):
							<strong>{Math.round(item.political.to_opposed_parties_share * 100)}%</strong> of
							{formatUSD(item.political.total_usd)} went to parties you flagged.
						</div>
					{/if}

					{#if alts.length > 0}
						<div class="sub-section">
							<div class="micro-label">Try instead</div>
							{#each alts as alt (alt.entity?.id ?? alt.entity?.name)}
								<div class="alt-box">
									<div class="alt-copy">
										<a href="/e/{alt.entity?.id}" class="alt-name">{alt.entity?.name}</a>
										<div class="alt-why">{alt.reason}</div>
									</div>
									<div class="alt-score">
										{alt.personal_score != null ? Math.round(alt.personal_score) : '—'}
									</div>
								</div>
							{/each}
						</div>
					{/if}
				</article>
			{/each}
		</div>

		{#if unresolvedItems.length > 0}
			<p class="unresolved-footer">
				Not scored yet:
				<strong>{unresolvedItems.map((u) => u.raw_input).join(', ')}</strong>. We couldn’t match
				{unresolvedItems.length === 1 ? 'it' : 'them'} to a company; we’ll look again.
			</p>
		{/if}
	</section>

	<!-- 5. Methods, Sources & Actions -->
	<section id="methods" class="methods-footer">
		<div class="methods-copy">
			<h2>How these scores work</h2>
			<p>
				Each incident comes from a public record and links to it. Scores weigh severity, legal
				outcome and age, roll up through company ownership, and are compared within each industry.
				No data never counts as clean.
			</p>
			<p>
				Scoring version {report.scoring_version}
				{#if report.as_of}
					· Data as of {formatFullDate(report.as_of)}
				{/if}
				{#if report.attribution?.length}
					· Sources:
					{report.attribution
						.map((a) => `${humanizeSource(a.source)} (${a.license})`)
						.join(', ')}.
				{/if}
			</p>
			<p>
				This link is the only way back to your report. Reports nobody opens for 12 months are
				deleted.
			</p>
		</div>

		<div class="methods-actions">
			<button
				type="button"
				class="text-action"
				onclick={() => openErrorModal('report', data.profileId, 'Your report')}
			>
				Report an error
			</button>
			<form
				method="POST"
				action="?/delete"
				onsubmit={(e) => {
					if (typeof confirm === 'function' && !confirm('Delete this profile permanently?')) {
						e.preventDefault();
					}
				}}
			>
				<button type="submit" class="btn btn-danger-outline">Delete my profile</button>
			</form>
		</div>
	</section>
</main>

<ReportErrorModal
	open={errorModalOpen}
	targetKind={errorTargetKind}
	targetId={errorTargetId}
	targetLabel={errorTargetLabel}
	onClose={() => (errorModalOpen = false)}
/>

<style>
	.report-main {
		padding-top: 36px;
		padding-bottom: 56px;
		display: flex;
		flex-direction: column;
		gap: 36px;
	}

	.hero-grid {
		display: flex;
		flex-wrap: wrap;
		gap: 32px;
		align-items: flex-start;
	}

	.hero-copy {
		flex: 999 1 500px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.eyebrow {
		font-size: 13px;
		font-weight: 600;
		letter-spacing: 0.6px;
		text-transform: uppercase;
		color: var(--accent);
	}

	.hero-copy h1 {
		font-size: clamp(32px, 5vw, 48px);
		line-height: 1.05;
		letter-spacing: -1px;
	}

	.band {
		color: var(--ink-muted);
		font-weight: 500;
	}

	.summary-lines {
		display: flex;
		flex-direction: column;
		gap: 10px;
		font-size: 17px;
		line-height: 1.5;
		max-width: 640px;
	}

	.muted-line {
		color: var(--ink-muted);
	}

	.politics-line {
		padding-top: 8px;
		border-top: 1px solid var(--border);
		font-size: 15px;
		color: var(--ink-secondary);
	}

	.score-card {
		flex: 1 1 280px;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.score-caption {
		font-size: 14px;
		color: var(--ink-muted);
	}

	.score-num-row {
		display: flex;
		align-items: baseline;
		gap: 6px;
	}

	.score-big {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 82px;
		line-height: 0.9;
		letter-spacing: -2px;
	}

	.score-denom {
		font-size: 20px;
		color: var(--ink-muted);
	}

	.coverage-block {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.coverage-head {
		display: flex;
		justify-content: space-between;
		gap: 8px;
		font-size: 13px;
	}

	.cov-label {
		font-weight: 500;
	}

	.cov-val {
		color: var(--ink-muted);
	}

	.cov-svg {
		width: 100%;
		height: 8px;
		display: block;
		border-radius: 4px;
	}

	.dealbreaker-stack {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.dealbreaker-box {
		background: var(--warn-tint);
		border: 1px solid var(--warn-border);
		border-radius: var(--radius-lg);
		padding: 20px 24px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 16px;
	}

	.db-icon {
		flex: none;
	}

	.db-copy {
		flex: 1 1 380px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.db-title {
		font-weight: 600;
		font-size: 16px;
		color: var(--warn-ink);
	}

	.db-detail {
		font-size: 15px;
		color: var(--warn-ink-body);
	}

	.section-stack {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.section-stack h2 {
		font-size: 26px;
		letter-spacing: -0.4px;
	}

	.section-sub {
		font-size: 15px;
		color: var(--ink-muted);
	}

	.product-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(330px, 100%), 1fr));
		gap: 16px;
	}

	.product-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.prod-head {
		display: flex;
		justify-content: space-between;
		gap: 12px;
	}

	.prod-title-col {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.prod-title-col h3 {
		font-family: var(--font-sans);
		font-size: 18px;
		font-weight: 600;
	}

	.entity-link {
		color: var(--ink);
		text-decoration: none;
	}

	.entity-link:hover {
		color: var(--accent);
		text-decoration: underline;
	}

	.prod-usage {
		font-size: 13px;
		color: var(--ink-muted);
	}

	.prod-score {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 36px;
		line-height: 1;
	}

	.sub-section {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.micro-label {
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 0.5px;
		text-transform: uppercase;
		color: var(--ink-muted);
	}

	.clean-note {
		font-size: 14px;
		color: var(--ink-muted);
	}

	.inc-row {
		display: flex;
		flex-direction: column;
		gap: 5px;
		padding-bottom: 10px;
		border-bottom: 1px solid var(--divider);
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
		color: var(--ink-muted);
	}

	.src-link {
		font-weight: 600;
	}

	.corrected-tag {
		font-size: 11px;
		color: var(--accent-ink);
		background: var(--accent-soft);
		padding: 1px 6px;
		border-radius: 6px;
	}

	.inc-quote {
		margin: 2px 0 0;
		padding-left: 10px;
		border-left: 2px solid var(--border);
		font-size: 12px;
		color: var(--ink-muted);
		line-height: 1.4;
	}

	.pol-fact {
		font-size: 13px;
		color: var(--ink-secondary);
		padding: 10px 12px;
		border-radius: 10px;
		background: var(--bg-subtle);
	}

	.alt-box {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 12px;
		background: var(--accent-tint);
		border-radius: 10px;
		padding: 10px 12px;
	}

	.alt-copy {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.alt-name {
		font-size: 14px;
		font-weight: 600;
		color: var(--ink);
		text-decoration: none;
	}

	.alt-name:hover {
		text-decoration: underline;
	}

	.alt-why {
		font-size: 12px;
		color: var(--accent-muted);
	}

	.alt-score {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 20px;
		color: var(--accent-ink);
	}

	.unresolved-footer {
		font-size: 14px;
		color: var(--ink-muted);
	}

	.unresolved-footer strong {
		color: var(--ink);
	}

	.methods-footer {
		border-top: 1px solid var(--border);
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
		color: var(--ink-muted);
	}

	.methods-copy h2 {
		font-size: 20px;
		margin-bottom: 4px;
	}

	.methods-actions {
		display: flex;
		flex-direction: column;
		gap: 10px;
		align-items: flex-start;
	}

	.text-action {
		border: none;
		background: transparent;
		padding: 8px 0;
		font-size: 14px;
		font-weight: 500;
		color: var(--accent);
		text-decoration: underline;
	}
</style>
