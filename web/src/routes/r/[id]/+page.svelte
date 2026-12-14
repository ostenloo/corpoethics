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
	const mirror = $derived(report.mirror);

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

	// "Compare with my values" on a company page links here with ?company=<id>.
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

	const ownershipGroups = $derived.by(() => {
		const groups = mirror?.ownership_groups ?? [];
		if (!focusCompany) return groups;
		return groups.filter(
			(g) =>
				g.parent_id === focusCompany ||
				g.parent_slug === focusCompany ||
				g.products.some((p) =>
					p.lineage.some((n) => n.entity_id === focusCompany || n.slug === focusCompany)
				)
		);
	});

	const yourValues = $derived(mirror?.your_values ?? []);
	const onRecord = $derived(mirror?.on_record ?? []);
	const noRecordsParents = $derived(mirror?.no_records_parents ?? []);
	const gaps = $derived(mirror?.gaps ?? []);
	const billBreakdowns = $derived(mirror?.bill_breakdowns ?? []);

	const valuesBase = $derived(
		mirror?.values_base ?? {
			matched_products: report.products.filter((p) => p.owner.values != null).length,
			total_products: report.products.length
		}
	);
	const noRecordProductCount = $derived(
		Math.max(0, valuesBase.total_products - valuesBase.matched_products)
	);
	const showOverallValues = $derived(
		report.effective_mode !== 'politics' && valuesBase.matched_products >= 2
	);

	const checkedSourcesList = $derived.by(() => {
		const byIssue = mirror?.checked_sources ?? {};
		const seen = new Set<string>();
		const out: { name: string; attribution: string; url: string }[] = [];
		for (const list of Object.values(byIssue)) {
			for (const src of list) {
				const key = `${src.name}|${src.url}`;
				if (seen.has(key)) continue;
				seen.add(key);
				out.push(src);
			}
		}
		out.sort((a, b) => a.name.localeCompare(b.name));
		return out;
	});

	// Unique parent companies for Politics closeness list.
	const politicsCompanies = $derived.by(() => {
		const seen = new Set<string>();
		const placed: {
			entity_id: string;
			slug?: string;
			name: string;
			closeness: number;
			products: string[];
		}[] = [];
		const unplaced: {
			entity_id: string;
			slug?: string;
			name: string;
			products: string[];
		}[] = [];
		const prodsByOwner = new Map<string, string[]>();
		for (const p of report.products) {
			const arr = prodsByOwner.get(p.owner.entity_id) ?? [];
			arr.push(p.label);
			prodsByOwner.set(p.owner.entity_id, arr);
		}
		for (const p of report.products) {
			if (seen.has(p.owner.entity_id)) continue;
			seen.add(p.owner.entity_id);
			const products = prodsByOwner.get(p.owner.entity_id) ?? [];
			if (p.owner.closeness != null) {
				placed.push({
					entity_id: p.owner.entity_id,
					slug: p.owner.slug,
					name: p.owner.name,
					closeness: p.owner.closeness,
					products
				});
			} else {
				unplaced.push({
					entity_id: p.owner.entity_id,
					slug: p.owner.slug,
					name: p.owner.name,
					products
				});
			}
		}
		placed.sort((a, b) => b.closeness - a.closeness || a.name.localeCompare(b.name));
		unplaced.sort((a, b) => a.name.localeCompare(b.name));
		return { placed, unplaced };
	});

	function describePoliticalPosition(
		econ: number | null | undefined,
		choices: number | null | undefined
	): string {
		if (econ == null && choices == null) return 'Not enough political answers to place your position.';
		const parts: string[] = [];
		if (econ != null) {
			if (econ <= -0.35) parts.push('stronger rules on business and public spending');
			else if (econ <= -0.12) parts.push('leaning toward more rules on business');
			else if (econ >= 0.35) parts.push('lighter regulation and lower taxes');
			else if (econ >= 0.12) parts.push('leaning toward lighter regulation');
			else parts.push('mixed on economic policy');
		}
		if (choices != null) {
			if (choices <= -0.35) parts.push('broader civil and personal-choice protections');
			else if (choices <= -0.12) parts.push('leaning toward broader personal-choice protections');
			else if (choices >= 0.35) parts.push('more traditional social and security policies');
			else if (choices >= 0.12) parts.push('leaning toward traditional social policies');
			else parts.push('mixed on personal-choice issues');
		}
		return `Your bill answers point toward ${parts.join(', and ')}.`;
	}

	onMount(() => {
		if (focusCompany) {
			document.getElementById('ownership')?.scrollIntoView({ block: 'start' });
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
			// non-fatal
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
			<a href="#methods" class="action-link">How this works</a>
			{#if editToken}
				<a href="/quiz?edit={profileId}" class="btn btn-secondary btn-sm">Edit answers</a>
			{/if}
			<button type="button" class="btn-ink btn-sm" onclick={copyShareLink}>
				{copiedShare ? 'Link copied!' : 'Copy share link'}
			</button>
		</div>
	</div>

	<!-- Hero: summary + evidence-based overview card -->
	<section class="hero-grid">
		<div class="hero-summary">
			<h1 class="display report-h1">What’s behind what you use</h1>
			{#if activeStep.summary.length > 0}
				<ul class="summary-list">
					{#each activeStep.summary as bullet, idx (idx)}
						<li>{bullet.text}</li>
					{/each}
				</ul>
			{:else}
				<p class="muted-lead">
					We matched {report.products.length}
					{report.products.length === 1 ? 'product' : 'products'} in your list to
					{ownershipGroups.length}
					{ownershipGroups.length === 1 ? 'parent company' : 'parent companies'}.
				</p>
			{/if}
		</div>

		<div class="card-shadow overall-card">
			<div class="overall-kicker">Summary of what we found</div>
			<div class="overall-parts">
				{#if report.effective_mode !== 'politics'}
					<div class="part-col">
						<span class="part-label">Values match</span>
						<span class="display part-big">
							{#if showOverallValues && activeStep.overall.values != null}
								{activeStep.overall.values}
							{:else}
								—
							{/if}
						</span>
					</div>
				{/if}
				{#if report.has_political_position && report.effective_mode !== 'values'}
					<div class="part-col">
						<span class="part-label">Political closeness</span>
						<span class="display part-big">
							{activeStep.overall.closeness != null ? activeStep.overall.closeness : '—'}
						</span>
					</div>
				{/if}
			</div>
			{#if report.effective_mode !== 'politics' && valuesBase.total_products > 0}
				<p class="overall-foot">
					Based on {valuesBase.matched_products} of your {valuesBase.total_products}
					{valuesBase.total_products === 1 ? 'product' : 'products'}.
					{#if noRecordProductCount > 0}
						We found no records for the other {noRecordProductCount} in our sources.
					{/if}
				</p>
				{#if !showOverallValues}
					<p class="overall-foot">
						We only show an overall values score when at least 2 of your products have records on
						issues you rated.
					</p>
				{/if}
			{:else}
				<p class="overall-foot">Weighted by how often you use each product.</p>
			{/if}
		</div>
	</section>

	<!-- 1. Who's behind your stuff -->
	<section class="report-sec" id="ownership">
		<div class="sec-head">
			<h2 class="display sec-h2">Who’s behind your stuff</h2>
		</div>

		{#if focusCompany}
			<div class="focus-banner" role="status">
				{#if ownershipGroups.length > 0}
					<span>
						Showing the products in this report that <strong>{focusName}</strong> is behind.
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

		<div class="ownership-grid">
			{#each ownershipGroups as grp (grp.parent_id)}
				<article class="card group-card">
					<div class="group-head">
						<h3>
							<a href="/e/{grp.parent_slug || grp.parent_id}" class="co-name">{grp.parent_name}</a>
						</h3>
						<p class="group-count">
							{#if grp.products.length > 1}
								{grp.products.length} of your products are made by {grp.parent_name}
							{:else}
								1 of your products is made by {grp.parent_name}
							{/if}
						</p>
					</div>

					<ul class="group-products">
						{#each grp.products as prod (prod.item_id)}
							<li class="group-prod-item">
								<div class="prod-row-top">
									<span class="prod-label">{prod.label}</span>
									<span class="prod-usage">Used {prod.usage}</span>
								</div>
								{#if prod.lineage.length > 1}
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
								{/if}
							</li>
						{/each}
					</ul>
				</article>
			{/each}
		</div>

		{#if report.unmatched.length > 0}
			<p class="unmatched-line">
				Not matched yet: <strong>{report.unmatched.join(', ')}</strong>. We couldn’t link
				{report.unmatched.length === 1 ? 'it' : 'them'} to a parent company yet.
			</p>
		{/if}
	</section>

	<!-- 2. What you care about -->
	{#if report.effective_mode !== 'politics' && yourValues.length > 0}
		<section class="report-sec" id="values">
			<h2 class="display sec-h2">What you care about</h2>
			<div class="olive-panel values-panel">
				<ul class="values-list">
					{#each yourValues as item (item.issue_code)}
						<li class="value-row">
							<div class="value-top">
								<div class="value-title-wrap">
									<span class="value-label">{item.label}</span>
									{#if item.is_top}
										<span class="top-badge">Top 3</span>
									{/if}
								</div>
								<span class="answer-pill answer-{item.answer_label.replace(/\s+/g, '-')}">
									{item.answer_label}
								</span>
							</div>
							{#if item.headline}
								<p class="value-case">
									{item.headline}
									{#if item.status_label}
										<span class="case-status">· {item.status_label}</span>
									{/if}
									{#if item.source_url}
										<a
											href={item.source_url}
											target="_blank"
											rel="noopener noreferrer"
											class="src-link"
										>
											Source
										</a>
									{/if}
								</p>
							{:else if item.plain}
								<p class="value-plain">{item.plain}</p>
							{/if}
						</li>
					{/each}
				</ul>
			</div>
		</section>
	{/if}

	<!-- 3. What's on record for your companies -->
	{#if report.effective_mode !== 'politics'}
		<section class="report-sec" id="on-record">
			<h2 class="display sec-h2">What’s on record for your companies</h2>
			<p class="sec-lead">
				Public records on the issues you rated, ordered by what matters most to you and how often
				you use each product.
			</p>

			{#if onRecord.length > 0}
				<div class="on-record-grid">
					{#each onRecord as entry (`${entry.parent_id}-${entry.issue_code}`)}
						<article class="card record-card" data-testid="report-on-record">
							<div class="record-head">
								<div>
									<h3>
										<a href="/e/{entry.parent_slug || entry.parent_id}" class="co-name">
											{entry.parent_name}
										</a>
									</h3>
									<div class="record-issue-line">
										<span class="record-issue">{entry.issue_label}</span>
										{#if entry.products.length > 0}
											<span class="record-prods">· {entry.products.join(', ')}</span>
										{/if}
									</div>
								</div>
								<div class="record-badges">
									<span class="count-pill">
										{#if entry.record_count > 0}
											{entry.record_count} {entry.record_count === 1 ? 'record' : 'records'}
										{:else if entry.has_metric}
											Public metric
										{/if}
									</span>
									{#if entry.display_score != null}
										<span class="score-pill" style="color: {scoreTone(entry.display_score)}">
											{entry.display_score}/100
										</span>
									{/if}
								</div>
							</div>

							{#if entry.top_incident}
								<div class="inc-row">
									<div class="inc-title">{entry.top_incident.title}</div>
									<div class="inc-meta">
										<span class="chip {statusChipClass(entry.top_incident.status)}">
											{entry.top_incident.status_phrase}
										</span>
										<span>
											{[
												entry.top_incident.agency || entry.top_incident.source_name,
												entry.top_incident.year ? String(entry.top_incident.year) : '',
												entry.top_incident.penalty_usd
													? formatMoney(entry.top_incident.penalty_usd)
													: ''
											]
												.filter(Boolean)
												.join(' · ')}
										</span>
										{#if entry.top_incident.source_url}
											<a
												href={entry.top_incident.source_url}
												target="_blank"
												rel="noopener noreferrer"
												class="src-link"
											>
												Source
											</a>
										{/if}
									</div>
								</div>
							{/if}
						</article>
					{/each}
				</div>
			{:else}
				<p class="muted-lead">
					No records found for your companies on the issues you rated in our public sources.
				</p>
			{/if}

			{#if noRecordsParents.length > 0}
				<details class="no-records-details" data-testid="report-no-records">
					<summary class="no-records-summary">
						No records found for {noRecordsParents.length}
						{noRecordsParents.length === 1 ? 'company' : 'companies'} on the issues you care about.
					</summary>
					<div class="no-records-body">
						<p class="no-records-note">
							No records found means none of the public sources below had a record for these
							companies — not that they are clean.
						</p>
						<ul class="no-records-list">
							{#each noRecordsParents as parent (parent.entity_id)}
								<li>
									<a href="/e/{parent.slug || parent.entity_id}">{parent.name}</a>
									{#if parent.products.length > 0}
										<span class="record-prods"> ({parent.products.join(', ')})</span>
									{/if}
								</li>
							{/each}
						</ul>

						{#if checkedSourcesList.length > 0}
							<div class="checked-sources">
								<div class="eyebrow-muted">What we checked</div>
								<ul class="checked-list">
									{#each checkedSourcesList as src (src.name + src.url)}
										<li>
											<a href={src.url} target="_blank" rel="noopener noreferrer">{src.name}</a>
											{#if src.attribution}
												<span class="src-attr"> — {src.attribution}</span>
											{/if}
										</li>
									{/each}
								</ul>
							</div>
						{/if}
					</div>
				</details>
			{/if}
		</section>
	{/if}

	<!-- 4. Where your values and your stuff disagree -->
	{#if report.effective_mode !== 'politics'}
		<section class="report-sec" id="gaps">
			<h2 class="display sec-h2">Where your values and your stuff disagree</h2>
			{#if gaps.length > 0}
				<ul class="gaps-list">
					{#each gaps as sentence, i (i)}
						<li class="gap-card" data-testid="report-gap">{sentence}</li>
					{/each}
				</ul>
			{:else}
				<p class="muted-lead">
					Nothing stood out — none of the issues you rated highly had records on the companies
					behind your stuff.
				</p>
			{/if}
		</section>
	{/if}

	<!-- 5. Politics -->
	{#if report.effective_mode !== 'values'}
		<section class="report-sec" id="politics">
			<div class="sec-head">
				<h2 class="display sec-h2">Politics</h2>
				{#if report.has_political_position}
					<a href="/r/{profileId}/map" class="sec-link">See everyone on the alignment map →</a>
				{/if}
			</div>

			{#if report.has_political_position}
				<p class="politics-lead">
					{describePoliticalPosition(report.you?.economy, report.you?.choices)}
				</p>

				{#if showBalanceControl}
					<section aria-labelledby="balance-heading" class="balance-panel">
						<div class="balance-controls">
							<h3 id="balance-heading" class="display balance-h2">Balance values and politics</h3>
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
							<div
								class="balance-meter"
								style:--values-weight="{valuesWeight}%"
								aria-hidden="true"
							></div>
							<p class="balance-formula" role="status">
								Fit = values match × {valuesWeight}% + political closeness × {politicsWeight}%
							</p>
						</div>
					</section>
				{/if}

				{#if politicsCompanies.placed.length > 0}
					<div class="politics-grid">
						{#each politicsCompanies.placed as co (co.entity_id)}
							<article class="card pol-card">
								<div class="pol-head">
									<div>
										<h3>
											<a href="/e/{co.slug || co.entity_id}" class="co-name">{co.name}</a>
										</h3>
										<div class="record-prods">{co.products.join(', ')}</div>
									</div>
									<div class="pol-score">
										<span class="display pol-num" style="color: {scoreTone(co.closeness)}">
											{co.closeness}
										</span>
										<span class="pol-sub">closeness</span>
									</div>
								</div>
							</article>
						{/each}
					</div>
				{/if}

				{#if billBreakdowns.length > 0}
					<div class="bills-wrap">
						<h3 class="bills-h3">How their PACs funded lawmakers on the bills you answered</h3>
						<div class="bills-grid">
							{#each billBreakdowns as cb (cb.entity_id)}
								<details class="card bill-co-card" open={billBreakdowns.length <= 3}>
									<summary class="bill-co-summary">
										<span class="co-name">{cb.name}</span>
										<span class="bill-count">
											{cb.bills.length} {cb.bills.length === 1 ? 'bill' : 'bills'}
										</span>
									</summary>
									<ul class="bill-rows">
										{#each cb.bills as b (b.bill_id)}
											<li class="bill-row">
												<strong>{cb.name}’s PAC:</strong>
												{b.yea_pct}% of dollars went to lawmakers who voted yes on
												<em>{b.bill_title}</em>. You said
												<strong>{b.your_vote === 'yea' ? 'yes' : 'no'}</strong>.
											</li>
										{/each}
									</ul>
								</details>
							{/each}
						</div>
					</div>
				{/if}

				{#if politicsCompanies.unplaced.length > 0}
					<p class="unplaced-line">
						Not enough political giving data:
						{#each politicsCompanies.unplaced as co, i (co.entity_id)}
							{i > 0 ? ', ' : ' '}
							<a href="/e/{co.slug || co.entity_id}">{co.name}</a>
						{/each}.
					</p>
				{/if}
			{:else}
				<p class="muted-lead">
					Not enough bill answers to place your political position yet.
					{#if editToken}
						<a href="/quiz?edit={profileId}">Edit your answers</a> to answer a few bill questions.
					{/if}
				</p>
			{/if}
		</section>
	{/if}

	<!-- 6. How this works -->
	<section id="methods" class="methods-sec">
		<div class="methods-copy">
			<h2 class="display methods-h2">How this works</h2>
			<p>
				<strong>Evidence, not silence.</strong> Every finding on this page comes from public
				enforcement records, government filings, or public metrics rolled up to the ultimate parent
				company. When we have no records for a company on an issue, we say “No records found” rather
				than giving it a clean score.
			</p>
			<p>
				<strong>Values match</strong> weighs each company’s public records by how much you said each
				issue bothers you and how often you use each product. We only show an overall values score
				when at least two of your products have records on issues you rated.
			</p>
			<p>
				<strong>Politics</strong> compares your answers on real U.S. congressional bills with how
				each company’s PAC funded lawmakers who voted on those same bills (FEC filings + roll-call
				votes). Closeness is 100 minus the distance between you and the company on the alignment
				map.
			</p>
			<p>
				Scoring version {report.scoring_version}
				{#if report.as_of}
					· Data as of {formatDate(report.as_of)}
				{/if}
				{#if report.updated_at}
					· Report updated {formatDate(report.updated_at)}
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
		gap: 44px;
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
		gap: 36px;
		align-items: flex-start;
	}

	.hero-summary {
		flex: 999 1 500px;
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
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	.overall-card {
		flex: 1 1 300px;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.overall-kicker {
		font-size: 14px;
		color: var(--muted);
	}

	.overall-parts {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
		gap: 16px;
	}

	.part-col {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.part-label {
		font-size: 12px;
		color: var(--muted);
	}

	.part-big {
		font-size: 56px;
		line-height: 0.95;
	}

	.overall-foot {
		font-size: 13px;
		line-height: 1.45;
		color: var(--muted);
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

	/* 1. Ownership groups */
	.ownership-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(340px, 100%), 1fr));
		gap: 16px;
	}

	.group-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.group-head {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.group-head h3 {
		font-size: 19px;
		font-weight: 600;
	}

	.group-count {
		font-size: 14px;
		color: var(--muted);
	}

	.group-products {
		list-style: none;
		padding: 0;
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.group-prod-item {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding-top: 10px;
		border-top: 1px solid var(--fill);
	}

	.prod-row-top {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: 8px;
	}

	.prod-label {
		font-size: 15px;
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
		font-size: 12px;
		font-weight: 500;
		padding: 3px 9px;
		border-radius: 999px;
		background: var(--fill);
		text-decoration: none;
	}

	.chain-pill:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.co-name {
		font-weight: 600;
		text-decoration: none;
	}

	.co-name:hover {
		text-decoration: underline;
	}

	.unmatched-line {
		font-size: 14px;
		color: var(--muted);
	}

	.unmatched-line strong {
		color: var(--ink);
	}

	/* 2. What you care about (olive panel) */
	.olive-panel {
		background: var(--olive-soft);
		border: 1.5px solid var(--olive);
		border-radius: 16px;
		padding: 20px 24px;
	}

	.values-list {
		list-style: none;
		padding: 0;
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.value-row {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding-bottom: 14px;
		border-bottom: 1px solid rgba(59, 42, 30, 0.12);
	}

	.value-row:last-child {
		padding-bottom: 0;
		border-bottom: none;
	}

	.value-top {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.value-title-wrap {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.value-label {
		font-size: 16px;
		font-weight: 600;
	}

	.top-badge {
		font-size: 11px;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		padding: 2px 8px;
		border-radius: 999px;
		background: var(--ink);
		color: var(--card);
	}

	.answer-pill {
		font-size: 12px;
		font-weight: 600;
		padding: 3px 10px;
		border-radius: 999px;
		background: var(--card);
		border: 1px solid var(--line);
	}

	.answer-a-lot {
		background: var(--olive);
		color: var(--card);
		border-color: var(--olive);
	}

	.value-case,
	.value-plain {
		font-size: 14px;
		line-height: 1.45;
		color: var(--ink-2);
	}

	.case-status {
		color: var(--muted);
		margin-left: 4px;
		margin-right: 6px;
	}

	/* 3. What's on record */
	.on-record-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(360px, 100%), 1fr));
		gap: 16px;
	}

	.record-card {
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.record-head {
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		gap: 12px;
	}

	.record-head h3 {
		font-size: 18px;
		font-weight: 600;
	}

	.record-issue-line {
		font-size: 13px;
		color: var(--muted);
		margin-top: 2px;
	}

	.record-issue {
		font-weight: 600;
		color: var(--ink-2);
	}

	.record-prods {
		color: var(--muted);
		font-size: 13px;
	}

	.record-badges {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 4px;
		flex: none;
	}

	.count-pill {
		font-size: 12px;
		font-weight: 600;
		padding: 3px 9px;
		border-radius: 999px;
		background: var(--fill);
	}

	.score-pill {
		font-size: 13px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}

	.inc-row {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding-top: 10px;
		border-top: 1px solid var(--fill);
	}

	.inc-title {
		font-size: 14px;
		font-weight: 500;
		line-height: 1.4;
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

	.no-records-details {
		border: 1px solid var(--line);
		border-radius: 14px;
		background: var(--card);
		padding: 14px 18px;
	}

	.no-records-summary {
		font-size: 14px;
		font-weight: 600;
		cursor: pointer;
	}

	.no-records-body {
		margin-top: 12px;
		display: flex;
		flex-direction: column;
		gap: 12px;
		font-size: 14px;
	}

	.no-records-note {
		color: var(--muted);
	}

	.no-records-list,
	.checked-list {
		padding-left: 18px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.checked-sources {
		padding-top: 10px;
		border-top: 1px solid var(--fill);
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.src-attr {
		color: var(--muted);
	}

	/* 4. Gaps */
	.gaps-list {
		list-style: none;
		padding: 0;
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.gap-card {
		background: var(--card);
		border: 1.5px solid var(--ink);
		border-left: 5px solid var(--orange);
		border-radius: 12px;
		padding: 16px 20px;
		font-size: 16px;
		line-height: 1.45;
	}

	/* 5. Politics */
	.politics-lead {
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	.politics-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr));
		gap: 14px;
	}

	.pol-card {
		padding: 16px 18px;
	}

	.pol-head {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 12px;
	}

	.pol-head h3 {
		font-size: 17px;
		font-weight: 600;
	}

	.pol-score {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
	}

	.pol-num {
		font-size: 32px;
		line-height: 1;
	}

	.pol-sub {
		font-size: 11px;
		color: var(--muted);
	}

	.bills-wrap {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.bills-h3 {
		font-size: 18px;
		font-weight: 600;
	}

	.bills-grid {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.bill-co-card {
		padding: 14px 18px;
	}

	.bill-co-summary {
		display: flex;
		justify-content: space-between;
		align-items: center;
		cursor: pointer;
		font-size: 15px;
	}

	.bill-count {
		font-size: 13px;
		color: var(--muted);
	}

	.bill-rows {
		margin: 12px 0 0;
		padding-left: 18px;
		display: flex;
		flex-direction: column;
		gap: 8px;
		font-size: 14px;
		line-height: 1.45;
	}

	.unplaced-line {
		font-size: 14px;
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
		font-size: clamp(20px, 2.8vw, 24px);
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

	.balance-meter {
		height: 10px;
		border: 1px solid var(--ink);
		border-radius: 999px;
		background: linear-gradient(
			to right,
			var(--mustard) var(--values-weight),
			var(--rust) var(--values-weight)
		);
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

	/* 6. Methods */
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
</style>
