<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { replaceState } from '$app/navigation';
	import { page } from '$app/stores';
	import { createBrowserApi } from '$lib/api/client';
	import type { components } from '$lib/api/client';
	import {
		formatCompactUSD,
		formatFullDate,
		formatMonth,
		formatPenalty,
		humanizeIssue,
		humanizeSource,
		industryLabel
	} from '$lib/format';
	import ReportErrorModal from '$lib/components/ReportErrorModal.svelte';
	import type { PageData } from './$types';

	type Incident = components['schemas']['Incident'];
	type YearCount = components['schemas']['YearCount'];
	type Company = components['schemas']['GroupCompany'];

	let { data }: { data: PageData } = $props();

	const entity = $derived(data.entity);
	const ex = $derived(data.explorer);

	// ------------------------------------------------------------------ issue names

	const issueNames = $derived.by(() => {
		const m: Record<string, string> = {};
		for (const iss of data.issues ?? []) m[iss.code] = iss.name;
		return m;
	});

	function issueName(code: string): string {
		return issueNames[code] || humanizeIssue(code);
	}

	// ------------------------------------------------------------------ header

	const isTop = $derived(data.lineage.length === 0);

	// The PAC belongs to the ultimate parent — /v1/entities/{id}/political rolls the
	// giving up to it — so the dot on the alignment map is the parent's, not this
	// entity's. Link there and say whose it is, rather than sending a brand slug to a
	// map that only holds placeable companies.
	const mapTarget = $derived(
		data.ultimateParentId && data.ultimateParentId !== entity.id
			? (data.lineage.find((l) => l.id === data.ultimateParentId) ?? null)
			: null
	);
	// Nearest parent first from the API; the breadcrumb reads from the top down.
	const chainTopDown = $derived([...data.lineage].reverse());

	const ticker = $derived((data.identifiers as Record<string, string[]>)?.ticker?.[0] ?? '');

	const factRow = $derived.by(() => {
		const bits: string[] = [];
		const industry =
			data.categories[0]?.name || industryLabel(entity.industry_code) || entity.description || '';
		if (industry) bits.push(industry);
		if (entity.kind === 'brand') bits.push('Brand');
		if (entity.is_public === true) bits.push(ticker ? `Public company (${ticker})` : 'Public company');
		else if (entity.is_public === false) bits.push('Private company');
		const brands = ex.brand_count ?? 0;
		const subs = ex.subsidiary_count ?? 0;
		if (brands > 0) bits.push(`${brands.toLocaleString('en-US')} brand${brands === 1 ? '' : 's'}`);
		if (subs > 0) bits.push(`${subs.toLocaleString('en-US')} subsidiar${subs === 1 ? 'y' : 'ies'}`);
		return bits;
	});

	let copied = $state(false);
	let errorModalOpen = $state(false);

	async function copyLink() {
		try {
			await navigator.clipboard.writeText(window.location.href);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			copied = false;
		}
	}

	// ------------------------------------------------------------------ tiles

	const stats = $derived(ex.stats);
	const hasGroup = $derived((ex.subsidiary_count ?? 0) > 0 || (ex.brand_count ?? 0) > 0);

	const tiles = $derived.by(() => {
		const mc = stats.most_common;
		const mr = stats.most_recent;
		const n10 = stats.incidents_10y;
		let commonSub = 'No incidents in the last 10 years';
		if (mc) {
			commonSub = `${mc.count} incident${mc.count === 1 ? '' : 's'}`;
			const top = mc.top_company;
			if (top && hasGroup) {
				const who = top.id === entity.id ? 'the parent itself' : top.name;
				commonSub += top.share >= 0.5 ? `, mostly at ${who}` : `, most at ${who} (${top.count})`;
			}
		}
		return [
			{
				label: 'Incidents',
				value: n10.toLocaleString('en-US'),
				sub: hasGroup ? 'in the last 10 years, whole group' : 'in the last 10 years',
				hot: false
			},
			{
				label: 'Penalties',
				value: stats.penalties_usd > 0 ? formatCompactUSD(stats.penalties_usd) : '$0',
				sub:
					stats.penalties_usd > 0 ? 'fines and damages on record' : 'no fines or damages on record',
				hot: false
			},
			{
				label: 'Most common',
				value: mc ? issueName(mc.issue) : 'None',
				sub: commonSub,
				hot: Boolean(mc)
			},
			{
				label: 'Most recent',
				value: mr ? formatMonth(mr.announced_on, true) : 'None',
				sub: mr ? `${mr.title}, ${mr.company.name}` : 'nothing on record',
				hot: false
			}
		];
	});

	// ------------------------------------------------------------------ what it owns

	function acquiredYear(c: Company): number | null {
		if (!c.acquired_on) return null;
		const y = new Date(c.acquired_on).getUTCFullYear();
		// Only recent acquisitions are worth a mention (spec v3).
		return y >= new Date().getUTCFullYear() - 10 ? y : null;
	}

	function companyMeta(c: Company): string {
		const bits: string[] = [];
		if (c.is_self) {
			bits.push(hasGroup ? 'The parent company itself' : 'This company');
		} else if (c.parent_id && c.parent_id !== entity.id && c.parent_name) {
			bits.push(`Subsidiary of ${c.parent_name}`);
		} else {
			bits.push(c.kind === 'fund' ? 'Fund' : 'Subsidiary');
		}
		const what = (c.description || '').trim() || industryLabel(c.industry_code);
		if (what && !c.is_self) bits.push(what.length > 48 ? `${what.slice(0, 46).trimEnd()}…` : what);
		const yr = acquiredYear(c);
		if (yr) bits.push(`acquired ${yr}`);
		if (c.brand_count > 0) bits.push(`${c.brand_count} brand${c.brand_count === 1 ? '' : 's'}`);
		return bits.join(' · ');
	}

	const companies = $derived(ex.companies ?? []);
	const maxCompany = $derived(Math.max(1, ...companies.map((c) => c.incidents_10y)));

	// ------------------------------------------------------------------ record by issue

	// Scores for this entity's own roll-up; a brand with no rows of its own falls back
	// to its group's.
	const scoreRows = $derived(data.ownScores.length > 0 ? data.ownScores : data.groupScores);
	const scoreByIssue = $derived.by(() => {
		const m: Record<string, (typeof scoreRows)[number]> = {};
		for (const s of scoreRows) m[s.issue] = s;
		return m;
	});

	const issueCards = $derived.by(() => {
		return (ex.issues ?? [])
			.filter((h) => !h.issue.startsWith('politics'))
			.filter((h) => {
				const s = scoreByIssue[h.issue];
				return s && s.coverage !== 'none' && h.count_all > 0;
			})
			.map((h) => {
				const s = scoreByIssue[h.issue];
				const score = s?.score ?? null;
				const max = Math.max(1, ...h.years);
				return {
					issue: h.issue,
					name: issueName(h.issue),
					count10: h.count_10y,
					countAll: h.count_all,
					score: score === null ? null : Math.round(score),
					bars: h.years.map((n, i) => ({
						n,
						year: ex.years[i],
						h: n ? `${Math.max(14, (n / max) * 100)}%` : '3px'
					}))
				};
			});
	});

	function verdict(score: number | null): { text: string; tone: string } {
		if (score === null) return { text: 'Not scored yet', tone: 'var(--muted)' };
		if (score < 40) return { text: 'Worse than most', tone: 'var(--orange)' };
		if (score < 60) return { text: 'About average', tone: 'var(--ink)' };
		return { text: 'Better than most', tone: 'var(--olive)' };
	}

	// Covered issues with nothing on record: listed in one line so a blank reads as
	// "we looked and found nothing", not "we didn't look". Uncovered issues never show.
	const cleanIssues = $derived.by(() => {
		const withIncidents = new Set((ex.issues ?? []).filter((h) => h.count_all > 0).map((h) => h.issue));
		return scoreRows
			.filter((s) => s.coverage !== 'none' && !s.issue.startsWith('politics'))
			.filter((s) => !withIncidents.has(s.issue))
			.map((s) => issueName(s.issue).toLowerCase())
			.sort();
	});

	// ------------------------------------------------------------------ incidents

	let issueFilter = $state('');
	let companyFilter = $state<{ id: string; name: string } | null>(null);
	let windowSel = $state<'10y' | 'all'>('10y');
	let sortSel = $state<'newest' | 'penalty'>('newest');

	let incidents = $state<Incident[]>([]);
	let nextCursor = $state<string | null>(null);
	let total = $state(0);
	let totalAll = $state(0);
	let yearCounts = $state<YearCount[]>([]);
	let loading = $state(false);
	// What kind of load is in flight: a filter change replaces the list, a page appends.
	let loadKind = $state<'reset' | 'more'>('reset');
	// The busy indicator only appears once a load has run long enough to notice, so a
	// fast response swaps the rows with no flash at all.
	let showBusy = $state(false);
	// The box's height while a filter change is in flight. Pinning it keeps the hidden
	// empty-state and the outgoing rows from resizing the box before the new rows land.
	let pinnedHeight = $state<number | null>(null);
	let loadError = $state('');
	let shutYears = $state<Record<string, boolean>>({});
	let openGroups = $state<Record<string, boolean>>({});
	let openRows = $state<Record<string, boolean>>({});

	let listBox = $state<HTMLDivElement | null>(null);
	let sentinel = $state<HTMLDivElement | null>(null);
	let endVisible = $state(false);
	let previousScrollTop = 0;
	let requestSeq = 0;

	// Keep a full page of similar incidents browsable without fetching more.
	function initialGroups(rows: Incident[], cursor: string | null): Record<string, boolean> {
		const key = rows[0]?.group_key;
		return cursor && key && rows.length > 1 && rows.every((row) => row.group_key === key)
			? { [key]: true }
			: {};
	}

	function companyName(id: string): string {
		if (id === entity.id) return entity.name;
		return companies.find((c) => c.id === id)?.name || 'this company';
	}

	// Server data in, client state reset: on first load and on navigation to another
	// company.
	$effect(() => {
		const d = data;
		untrack(() => {
			issueFilter = d.filters.issue;
			companyFilter = d.filters.company
				? { id: d.filters.company, name: companyName(d.filters.company) }
				: null;
			windowSel = d.filters.window;
			sortSel = d.filters.sort;
			incidents = d.incidents;
			nextCursor = d.incNextCursor;
			total = d.incTotal;
			totalAll = d.incTotalAll;
			yearCounts = d.yearCounts;
			shutYears = {};
			openGroups = initialGroups(incidents, nextCursor);
			previousScrollTop = 0;
			listBox?.scrollTo({ top: 0 });
			openRows = {};
			loadError = '';
			loading = false;
			pinnedHeight = null;
			requestSeq++;
		});
	});

	function syncURL() {
		const url = new URL($page.url);
		const set = (k: string, v: string, dflt = '') => {
			if (v && v !== dflt) url.searchParams.set(k, v);
			else url.searchParams.delete(k);
		};
		set('issue', issueFilter);
		set('company', companyFilter?.id ?? '');
		set('window', windowSel, '10y');
		set('sort', sortSel, 'newest');
		try {
			replaceState(url, {});
		} catch {
			// The router is not ready yet; the filters still apply.
		}
	}

	async function fetchPage(reset: boolean) {
		if (!reset && (!nextCursor || loading)) return;
		const seq = reset ? ++requestSeq : requestSeq;
		if (reset && listBox) pinnedHeight = listBox.offsetHeight;
		loadKind = reset ? 'reset' : 'more';
		loading = true;
		loadError = '';
		try {
			const api = createBrowserApi();
			const res = await api.GET('/v1/entities/{id}/incidents', {
				params: {
					path: { id: entity.id },
					query: {
						scope: 'group',
						window: windowSel,
						sort: sortSel,
						limit: 20,
						...(issueFilter ? { issue: issueFilter } : {}),
						...(companyFilter ? { company: companyFilter.id } : {}),
						...(!reset && nextCursor ? { cursor: nextCursor } : {})
					}
				}
			});
			if (seq !== requestSeq) return; // a newer filter change won
			if (!res.data) {
				loadError = 'Could not load incidents. Try again.';
				return;
			}
			const got = res.data.incidents ?? [];
			if (reset) {
				incidents = got;
				shutYears = {};
				openGroups = initialGroups(got, res.data.next_cursor ?? null);
				previousScrollTop = 0;
				listBox?.scrollTo({ top: 0 });
			} else {
				const seen = new Set(incidents.map((i) => i.id));
				incidents = [...incidents, ...got.filter((i) => !seen.has(i.id))];
			}
			nextCursor = res.data.next_cursor ?? null;
			total = res.data.total ?? total;
			totalAll = res.data.total_all ?? totalAll;
			yearCounts = res.data.year_counts ?? yearCounts;
		} catch {
			if (seq === requestSeq) loadError = 'Could not load incidents. Try again.';
		} finally {
			if (seq === requestSeq) {
				loading = false;
				pinnedHeight = null;
			}
		}
	}

	$effect(() => {
		if (!loading) {
			showBusy = false;
			return;
		}
		const t = setTimeout(() => (showBusy = true), 250);
		return () => clearTimeout(t);
	});

	function applyFilters() {
		syncURL();
		fetchPage(true);
	}

	function pickIssue(code: string) {
		issueFilter = issueFilter === code ? '' : code;
		applyFilters();
	}

	function pickCompany(id: string, name: string) {
		companyFilter = companyFilter?.id === id ? null : { id, name };
		applyFilters();
	}

	function setWindow(w: '10y' | 'all') {
		if (windowSel === w) return;
		windowSel = w;
		applyFilters();
	}

	function setSort(s: 'newest' | 'penalty') {
		if (sortSel === s) return;
		sortSel = s;
		applyFilters();
	}

	// Radio groups move with the arrow keys, as the pattern expects.
	function radioKeys(e: KeyboardEvent, opts: string[], cur: string, pick: (v: string) => void) {
		if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)) return;
		e.preventDefault();
		const i = opts.indexOf(cur);
		const step = e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1;
		const next = opts[(i + step + opts.length) % opts.length];
		pick(next);
		const group = (e.currentTarget as HTMLElement).closest('[role="radiogroup"]');
		tick().then(() => group?.querySelector<HTMLButtonElement>('[aria-checked="true"]')?.focus());
	}

	function scrollIncidents(event: Event & { currentTarget: HTMLDivElement }) {
		const box = event.currentTarget;
		const down = box.scrollTop > previousScrollTop;
		previousScrollTop = Math.max(0, box.scrollTop);
		if (down && !loadError && box.scrollHeight - box.clientHeight - box.scrollTop <= 240) {
			fetchPage(false);
		}
	}

	// A collapsed group can leave no room to scroll. Offer a button at the
	// end, but never start a request just because the end is visible.
	$effect(() => {
		const box = listBox;
		const end = sentinel;
		if (!box || !end) return;
		const io = new IntersectionObserver((entries) => {
			endVisible = entries[entries.length - 1].isIntersecting;
		}, { root: box });
		io.observe(end);
		return () => io.disconnect();
	});

	// Rows from the same company, issue and incident type collapse into the first
	// (newest, or biggest) one, with "+N similar at X" expanding them in place.
	const grouped = $derived.by(() => {
		const lead: Record<string, string> = {};
		const extra: Record<string, number> = {};
		for (const i of incidents) {
			const k = i.group_key || i.id;
			if (!lead[k]) lead[k] = i.id;
			else extra[k] = (extra[k] ?? 0) + 1;
		}
		const visible = incidents.filter((i) => {
			const k = i.group_key || i.id;
			return lead[k] === i.id || openGroups[k];
		});
		return { lead, extra, visible };
	});

	const yearCountMap = $derived.by(() => {
		const m: Record<string, number> = {};
		for (const y of yearCounts) m[String(y.year)] = y.count;
		return m;
	});

	const yearSections = $derived.by(() => {
		if (sortSel === 'penalty') return [];
		const out: { year: string; rows: Incident[] }[] = [];
		for (const i of grouped.visible) {
			const y = (i.announced_on || '').slice(0, 4);
			const last = out[out.length - 1];
			if (last && last.year === y) last.rows.push(i);
			else out.push({ year: y, rows: [i] });
		}
		return out;
	});

	const filtered = $derived(Boolean(issueFilter || companyFilter));
	const resultLine = $derived(
		`${incidents.length.toLocaleString('en-US')} of ${total.toLocaleString('en-US')} loaded${filtered ? ' · filtered' : ''}`
	);

	function statusChip(status: string): { label: string; cls: string } {
		switch (status) {
			case 'adjudicated':
				return { label: 'Found liable', cls: 'st-found' };
			case 'admitted':
				return { label: 'Pleaded guilty', cls: 'st-found' };
			case 'settled':
				return { label: 'Settled', cls: 'st-settled' };
			case 'charged':
				return { label: 'Charged', cls: 'st-charged' };
			case 'allegation':
				return { label: 'Alleged', cls: 'st-alleged' };
			case 'dismissed':
				return { label: 'Dismissed', cls: 'st-closed' };
			case 'overturned':
				return { label: 'Overturned', cls: 'st-closed' };
			default:
				return { label: status, cls: 'st-alleged' };
		}
	}

	function sourceLabel(src: string | undefined): string {
		return humanizeSource(src || 'Source');
	}

	// ------------------------------------------------------------------ politics and context

	const polSplit = $derived.by(() => {
		const bp = data.political?.by_party ?? {};
		const rep = bp['REP'] ?? 0;
		const dem = bp['DEM'] ?? 0;
		const other = Object.entries(bp)
			.filter(([k]) => k !== 'REP' && k !== 'DEM')
			.reduce((a, [, v]) => a + (v || 0), 0);
		const sum = rep + dem + other;
		if (sum <= 0) return null;
		const pct = (v: number) => Math.round((v / sum) * 100);
		return { rep, dem, other, repPct: pct(rep), demPct: pct(dem), otherPct: pct(other) };
	});
	const lobbying = $derived(data.political?.lobbying_total_usd ?? 0);

	// The bar's three colours carried no key: the legend names the shares but never
	// says which colour is which. Hovering (or tapping) a segment names it.
	type PartyKey = 'rep' | 'dem' | 'oth';
	let partyHover = $state<PartyKey | null>(null);

	const partySegments = $derived.by(() => {
		const s = polSplit;
		if (!s) return [];
		const rows: { key: PartyKey; label: string; pct: number; usd: number }[] = [
			{ key: 'rep', label: 'Republicans', pct: s.repPct, usd: s.rep },
			{ key: 'dem', label: 'Democrats', pct: s.demPct, usd: s.dem },
			{ key: 'oth', label: 'Other parties and unaffiliated', pct: s.otherPct, usd: s.other }
		];
		return rows.filter((r) => r.pct > 0);
	});

	const partyTip = $derived(partySegments.find((r) => r.key === partyHover) ?? null);

	// Three anchor positions rather than one centred on the segment: the card is wider
	// than a narrow segment, so centring on a 1% sliver would hang it off the card.
	const partyTipAnchor = $derived.by(() => {
		if (!partyTip) return 'mid';
		let start = 0;
		for (const r of partySegments) {
			if (r.key === partyTip.key) break;
			start += r.pct;
		}
		const centre = start + partyTip.pct / 2;
		return centre <= 33 ? 'start' : centre >= 67 ? 'end' : 'mid';
	});

	const contextSignals = $derived(
		data.positiveSignals.filter((s) => s.basis === 'metric' || s.metric === 'ghgrp_co2e_tonnes')
	);
	const certSignals = $derived(
		data.positiveSignals.filter((s) => !(s.basis === 'metric' || s.metric === 'ghgrp_co2e_tonnes'))
	);

	function signalLabel(metric: string, year: number | null | undefined): string {
		const names: Record<string, string> = {
			ghgrp_co2e_tonnes: 'Greenhouse gas emissions',
			ghgrp_facilities: 'Facilities reporting to EPA',
			b_impact_score: 'B Impact Score'
		};
		const name = names[metric] || metric.replace(/_/g, ' ');
		return year ? `${name}, ${year}` : name;
	}

	function signalValue(metric: string, val: number | null | undefined): string {
		if (val == null) return 'Certified';
		if (metric === 'ghgrp_co2e_tonnes') {
			if (val >= 1e6) return `${(val / 1e6).toFixed(1)}M t CO₂e`;
			if (val >= 1e3) return `${Math.round(val / 1e3).toLocaleString('en-US')}K t CO₂e`;
			return `${Math.round(val).toLocaleString('en-US')} t CO₂e`;
		}
		return Number.isInteger(val) ? val.toLocaleString('en-US') : val.toFixed(1);
	}

	const updatedOn = $derived(ex.data_updated ? formatFullDate(ex.data_updated) : '');
</script>

<svelte:head>
	<title>{entity.name} · corpoethics</title>
</svelte:head>

<main class="wrap co-main">
	<!-- Header -->
	<section class="co-head" aria-labelledby="co-name">
		<nav aria-label="Ownership" class="own-line">
			{#if isTop}
				<span>Top of its ownership chain</span>
			{:else}
				<span class="own-label">Owned by</span>
				<ol class="crumbs">
					{#each chainTopDown as step, i (step.id + '-' + step.depth)}
						<li>
							<a
								href="/e/{step.slug || step.id}"
								title={[
									step.relation.replace('_', ' '),
									step.stake_pct != null ? `${Math.round(step.stake_pct)}%` : '',
									step.since ? `since ${step.since.slice(0, 4)}` : '',
									step.sources?.length ? step.sources.map(humanizeSource).join(', ') : ''
								]
									.filter(Boolean)
									.join(' · ')}>{step.name}</a
							>{#if step.stake_pct != null && step.stake_pct < 100}<span class="crumb-note">
									({Math.round(step.stake_pct)}%)</span
								>{/if}{#if step.conflict}<span class="conflict-flag" title="Sources disagree on this parent">
									conflict flagged</span
								>{/if}
							{#if i < chainTopDown.length - 1}<span class="crumb-sep" aria-hidden="true">›</span>{/if}
						</li>
					{/each}
				</ol>
			{/if}
			{#each data.minorityOwners as m (m.id)}
				<span aria-hidden="true">·</span>
				<span>
					Partly owned by <a href="/e/{m.slug || m.id}">{m.name}</a>
					({m.stake_pct != null ? `${Math.round(m.stake_pct)}%, ` : ''}not counted)
				</span>
			{/each}
		</nav>
		{#if data.hasConflict}
			<p class="conflict-note">
				Sources disagree on part of this ownership chain. The higher-priority filing is used while a
				person reviews it.
			</p>
		{/if}

		<div class="name-row">
			<div class="name-block">
				<h1 id="co-name" class="display co-h1">{entity.name}</h1>
				{#if factRow.length > 0}
					<p class="fact-row">{factRow.join(' · ')}</p>
				{/if}
			</div>
			<div class="head-actions">
				<button type="button" class="pill-btn pill-quiet" onclick={copyLink} aria-live="polite">
					{copied ? 'Link copied' : 'Copy link'}
				</button>
			</div>
		</div>

		<div class="tiles">
			{#each tiles as t (t.label)}
				<div class="tile" class:hot={t.hot}>
					<span class="tile-label">{t.label}</span>
					<span class="tile-value display">{t.value}</span>
					<span class="tile-sub">{t.sub}</span>
				</div>
			{/each}
		</div>

		<nav aria-label="On this page" class="jumps">
			<a href="#ownership">What it owns</a>
			<a href="#record">Record by issue</a>
			<a href="#incidents">Incidents</a>
			<a href="#politics">Political spending</a>
		</nav>
	</section>

	<!-- What it owns -->
	<section id="ownership" class="sec" aria-labelledby="own-h">
		<h2 id="own-h" class="display sec-h2">What it owns</h2>
		<div class="card-box">
			<div class="card-head">
				<h3>Companies in the group</h3>
				<span class="muted-13">Bars show incidents in the last 10 years. Open one to see its own page.</span>
			</div>
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<!-- A scrolling region must take focus so keyboard users can scroll it. -->
			<div class="units-scroll" tabindex="0" role="region" aria-label="Companies in the group, scrolls">
				<div class="units-grid">
					{#each companies as c (c.id)}
						<!-- Navigation, not a filter: a list of company names reads as places to go,
						     and a filter here would act on a list the reader cannot see. Filtering
						     by company lives in the incident rows themselves. -->
						<svelte:element
							this={c.is_self ? 'div' : 'a'}
							href={c.is_self ? undefined : `/e/${c.slug || c.id}`}
							class="unit"
							class:is-self={c.is_self}
						>
							<span class="unit-text">
								<span class="unit-name">{c.name}</span>
								<span class="unit-meta">{companyMeta(c)}</span>
							</span>
							<span class="unit-bar" aria-hidden="true">
								<span style="width: {(c.incidents_10y / maxCompany) * 100}%"></span>
							</span>
							<span class="unit-n">{c.incidents_10y}</span>
						</svelte:element>
					{/each}
				</div>
			</div>
			<p class="units-line">
				{[
					`${companies.length.toLocaleString('en-US')} ${companies.length === 1 ? 'company' : 'companies'} in the group`,
					companies.length > 12 ? 'scroll for more' : '',
					!hasGroup ? 'no subsidiaries on record' : '',
					'brands are reached through'
				]
					.filter(Boolean)
					.join(' · ')}
				<a href="/search">search</a>
			</p>
		</div>
	</section>

	<!-- Record by issue -->
	<section id="record" class="sec" aria-labelledby="record-h">
		<div class="sec-head">
			<h2 id="record-h" class="display sec-h2">Record by issue</h2>
			<span class="muted-13">
				Last 10 years{hasGroup ? ', whole group' : ''} · score is 0–100 against companies in its
				industry, higher is cleaner
			</span>
		</div>
		{#if issueCards.length > 0}
			<div class="issue-grid">
				{#each issueCards as c (c.issue)}
					{@const on = issueFilter === c.issue}
					{@const v = verdict(c.score)}
					<button type="button" class="issue-card" class:on aria-pressed={on} onclick={() => pickIssue(c.issue)}>
						<span class="ic-top">
							<span class="ic-name-block">
								<span class="ic-name">{c.name}</span>
								<span class="ic-count">
									{`${c.count10} incident${c.count10 === 1 ? '' : 's'}${c.countAll > c.count10 ? ` · ${c.countAll} in all` : ''}`}
								</span>
							</span>
							<span class="ic-score-block">
								<span class="ic-score display" style="color: {v.tone}">{c.score ?? '—'}</span>
								<span class="ic-verdict" style="color: {v.tone}">{v.text}</span>
							</span>
						</span>
						<span class="ic-bars" aria-hidden="true">
							{#each c.bars as b (b.year)}
								<span class="ic-bar" class:zero={!b.n} style="height: {b.h}" title="{b.year}: {b.n}"></span>
							{/each}
						</span>
						<span class="sr-only">
							Incidents per year: {c.bars.map((b) => `${b.year} ${b.n}`).join(', ')}.
						</span>
						<span class="ic-axis">
							<span>{ex.years[0]}</span>
							<span>{on ? 'Showing below · click to clear' : 'Click to see incidents'}</span>
							<span>{ex.years[ex.years.length - 1]}</span>
						</span>
					</button>
				{/each}
			</div>
		{:else}
			<p class="empty-note">No incidents on record under any issue we cover.</p>
		{/if}
		{#if cleanIssues.length > 0}
			<p class="clean-line">
				<strong>No incidents on record:</strong>
				{cleanIssues.join(', ')}. We check these sources for every company, so a blank here means
				nothing was found, not that we didn’t look.
			</p>
		{/if}
	</section>

	<!-- Incidents -->
	<section id="incidents" class="sec" aria-labelledby="inc-h">
		<div class="sec-head">
			<h2 id="inc-h" class="display sec-h2">Incidents</h2>
			<span class="result-line" aria-live="polite">{resultLine}</span>
		</div>

		<div id="inc-body" class="inc-body">
				<div class="controls">
					{#if issueFilter}
						<button type="button" class="filter-chip" aria-label="Remove filter {issueName(issueFilter)}" onclick={() => pickIssue(issueFilter)}>
							{issueName(issueFilter)}
							<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" /></svg>
						</button>
					{/if}
					{#if companyFilter}
						<button type="button" class="filter-chip" aria-label="Remove filter {companyFilter.name}" onclick={() => companyFilter && pickCompany(companyFilter.id, companyFilter.name)}>
							{companyFilter.name}
							<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" /></svg>
						</button>
					{/if}
					<div class="seg" role="radiogroup" aria-label="Time range">
						{#each [['10y', 'Last 10 years'], ['all', 'All years']] as [v, label] (v)}
							<button
								type="button"
								role="radio"
								aria-checked={windowSel === v}
								tabindex={windowSel === v ? 0 : -1}
								class:on={windowSel === v}
								onclick={() => setWindow(v as '10y' | 'all')}
								onkeydown={(e) => radioKeys(e, ['10y', 'all'], windowSel, (x) => setWindow(x as '10y' | 'all'))}
							>{label}</button>
						{/each}
					</div>
					<div class="seg" role="radiogroup" aria-label="Sort">
						{#each [['newest', 'Newest'], ['penalty', 'Biggest penalty']] as [v, label] (v)}
							<button
								type="button"
								role="radio"
								aria-checked={sortSel === v}
								tabindex={sortSel === v ? 0 : -1}
								class:on={sortSel === v}
								onclick={() => setSort(v as 'newest' | 'penalty')}
								onkeydown={(e) => radioKeys(e, ['newest', 'penalty'], sortSel, (x) => setSort(x as 'newest' | 'penalty'))}
							>{label}</button>
						{/each}
					</div>
					<span class="muted-13">Tip: click an issue or a company above to filter.</span>
				</div>

				{#snippet row(i: Incident)}
					{@const key = i.group_key || i.id}
					{@const isLead = grouped.lead[key] === i.id}
					{@const more = isLead ? (grouped.extra[key] ?? 0) : 0}
					{@const st = statusChip(i.status)}
					{@const who = i.group_entity}
					{@const rowOpen = Boolean(openRows[i.id])}
					<li class="inc-row" class:similar={!isLead}>
						<span class="inc-month">{formatMonth(i.announced_on, sortSel === 'penalty')}</span>
						<div class="inc-mid">
							<div class="inc-title-line">
								{#if i.issues?.length}
									<span class="issue-tag">{issueName(i.issues[0])}</span>
								{/if}
								<span class="inc-title">{i.plain_title || i.title}</span>
							</div>
							<div class="inc-detail" class:open={rowOpen} id="detail-{i.id}">
								{i.summary}
								{#if rowOpen}
									<span class="raw-title">Source record: {i.raw_title || i.title}</span>
								{/if}
							</div>
							<div class="inc-meta">
								{#if who?.id}
									{@const whoId = who.id}
									<button type="button" class="who-chip" class:on={companyFilter?.id === whoId} aria-pressed={companyFilter?.id === whoId} onclick={() => pickCompany(whoId, who.name ?? 'this company')}>{who.name}</button>
								{/if}
								<span>{i.agency || sourceLabel(i.source)}</span>
								{#if i.evidence?.[0]?.url}
									<a href={i.evidence[0].url} target="_blank" rel="noopener noreferrer" class="src-link">{sourceLabel(i.source)} ↗</a>
								{/if}
								<button type="button" class="text-btn" aria-expanded={rowOpen} aria-controls="detail-{i.id}" onclick={() => (openRows = { ...openRows, [i.id]: !rowOpen })}>
									{rowOpen ? 'Less' : 'More'}
								</button>
								{#if more > 0}
									<button type="button" class="similar-btn" aria-expanded={Boolean(openGroups[key])} onclick={() => (openGroups = { ...openGroups, [key]: !openGroups[key] })}>
										{openGroups[key] ? 'Hide similar' : `+${more} similar at ${who?.name ?? 'this company'}`}
									</button>
								{/if}
							</div>
						</div>
						<div class="inc-right">
							<span class="status {st.cls}">{st.label}</span>
							<span class="inc-pen">{formatPenalty(i.penalty_usd)}</span>
						</div>
					</li>
				{/snippet}

				<div class="inc-frame">
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<div
					class="inc-box"
					class:is-stale={showBusy && loadKind === 'reset'}
					style:min-height={pinnedHeight ? `${pinnedHeight}px` : null}
					bind:this={listBox}
					onscroll={scrollIncidents}
					tabindex="0"
					role="region"
					aria-label="Incident list, scrolls"
					aria-busy={loading}
				>
					{#if sortSel === 'penalty'}
						{#if grouped.visible.length > 0}
							<div class="pen-head">Largest penalties first</div>
							<ul class="inc-list">
								{#each grouped.visible as i (i.id)}
									{@render row(i)}
								{/each}
							</ul>
						{/if}
					{:else}
						{#each yearSections as y (y.year)}
							{@const shut = Boolean(shutYears[y.year])}
							{@const n = yearCountMap[y.year] ?? y.rows.length}
							<div class="year-block">
								<button type="button" class="year-head" aria-expanded={!shut} onclick={() => (shutYears = { ...shutYears, [y.year]: !shut })}>
									<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d={shut ? 'M6 9l6 6 6-6' : 'M6 15l6-6 6 6'} />
									</svg>
									<span class="year-num display">{y.year}</span>
									<span class="year-count">{n} incident{n === 1 ? '' : 's'}</span>
								</button>
								{#if !shut}
									<ul class="inc-list">
										{#each y.rows as i (i.id)}
											{@render row(i)}
										{/each}
									</ul>
								{/if}
							</div>
						{/each}
					{/if}

					{#if !loading && grouped.visible.length === 0}
						<p class="inc-empty">
							{totalAll === 0 && !filtered
								? windowSel === '10y'
									? 'No incidents on record in the last 10 years.'
									: 'No incidents on record.'
								: 'No incidents match these filters.'}
						</p>
					{/if}
					{#if loadError}
						<p class="inc-empty">
							{loadError}
							<button type="button" class="text-btn" onclick={() => fetchPage(loadKind === 'reset')}>Retry</button>
						</p>
					{/if}
					<div bind:this={sentinel} class="sentinel" aria-hidden="true"></div>
				</div>
				<!-- Drawn over the box, not inside its flow, so it never changes the layout:
				     along the top for a filter change, along the bottom for the next page. -->
				{#if showBusy}
					<div class="inc-busy" class:at-bottom={loadKind === 'more'} aria-hidden="true"><span></span></div>
				{/if}
				<p class="sr-only" role="status">{loading ? 'Loading incidents…' : ''}</p>
				</div>
				{#if nextCursor && endVisible && !loading && !loadError}
					<p class="inc-more">
						<button type="button" class="text-btn" onclick={() => fetchPage(false)}>
							Load more incidents
						</button>
					</p>
				{/if}
		</div>
	</section>

	<!-- Political spending and other public data -->
	<section id="politics" class="pol-grid" aria-labelledby="pol-h">
		<div class="card-box pol-card">
			<h2 id="pol-h" class="display card-h2">Political spending</h2>
			{#if polSplit}
				<p class="muted-13">
					Company PAC giving{data.political?.cycle ? `, ${data.political.cycle} cycle` : ''} (FEC).
				</p>
				<!-- The bar stays aria-hidden: the legend below already states every share in
				     text, so this is a pointer convenience, not a second source of truth. -->
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<!-- svelte-ignore a11y_click_events_have_key_events -->
				<div
					class="party-bar-wrap"
					aria-hidden="true"
					onmouseleave={() => (partyHover = null)}
				>
					<div class="party-bar">
						{#each partySegments as seg (seg.key)}
							<span
								class={seg.key}
								class:lit={partyHover === seg.key}
								style="width: {seg.pct}%"
								data-testid="party-seg-{seg.key}"
								onmouseenter={() => (partyHover = seg.key)}
								onclick={() => (partyHover = partyHover === seg.key ? null : seg.key)}
							></span>
						{/each}
					</div>
					{#if partyTip}
						<span class="party-tip {partyTipAnchor}" data-testid="party-tip">
							<span class="party-swatch {partyTip.key}"></span>
							<strong>{partyTip.label}</strong>
							{partyTip.pct}% · {formatCompactUSD(partyTip.usd)}
						</span>
					{/if}
				</div>
				<div class="party-legend">
					<span><strong>{polSplit.repPct}%</strong> to Republicans · {formatCompactUSD(polSplit.rep)}</span>
					<span><strong>{polSplit.demPct}%</strong> to Democrats · {formatCompactUSD(polSplit.dem)}</span>
					{#if polSplit.other > 0}
						<span><strong>{polSplit.otherPct}%</strong> to others · {formatCompactUSD(polSplit.other)}</span>
					{/if}
				</div>
			{:else}
				<p class="muted-14">No company PAC giving on record with the FEC.</p>
			{/if}
			<div class="lobby-line">
				{#if lobbying > 0}
					Lobbying: <strong>{formatCompactUSD(lobbying)}</strong>{data.political?.cycle ? ` in ${data.political.cycle}` : ''} (Senate LDA)
				{:else}
					No federal lobbying on record (Senate LDA).
				{/if}
			</div>
			<!-- The public map, not the reader's own quiz report: this is a company page,
			     and /r/{id}/map only contains the handful of items in one saved report. -->
			{#if mapTarget}
				<a href="/map?company={mapTarget.slug}" class="card-link">
					See where {mapTarget.name} sits on the alignment map →
				</a>
			{:else}
				<a href="/map?company={entity.slug}" class="card-link">
					See where it sits on the alignment map →
				</a>
			{/if}
		</div>
		<div class="card-box pol-card">
			<h2 class="display card-h2">Other public data</h2>
			<p class="muted-13">Shown for context. Not part of any score.</p>
			{#if contextSignals.length > 0}
				<!-- Signal records can share a source, metric and year. These display-only rows need no keys. -->
				{#each contextSignals as sig}
					<div class="kv"><span>{signalLabel(sig.metric, sig.year)}</span><strong>{signalValue(sig.metric, sig.value)}</strong></div>
				{/each}
				<div class="muted-13 card-foot">
					Source: {[...new Set(contextSignals.map((s) => s.source === 'ghgrp' ? 'EPA Greenhouse Gas Reporting Program' : humanizeSource(s.source)))].join(', ')}
				</div>
			{:else}
				<p class="muted-14">No emissions or other public filings on record.</p>
			{/if}
			{#if certSignals.length > 0}
				<div class="cert-block">
					<span class="muted-13">Certifications and ratings, reported separately and never netted against harms:</span>
					{#each certSignals as sig}
						<div class="kv"><span>{humanizeSource(sig.source)} · {signalLabel(sig.metric, sig.year)}</span><strong>{signalValue(sig.metric, sig.value)}</strong></div>
					{/each}
				</div>
			{/if}
		</div>
	</section>

	<footer class="co-foot">
		<button type="button" class="foot-link" onclick={() => (errorModalOpen = true)}>Report an error on this page</button>
		<a href="/about" class="foot-link">How scores work</a>
		<a href="/sources" class="foot-link">Sources</a>
		{#if updatedOn}
			<span class="foot-muted">Data updated {updatedOn}</span>
		{/if}
		{#if entity.corrected_on}
			<span class="foot-muted">Last human correction {formatFullDate(entity.corrected_on)}</span>
		{/if}
	</footer>
</main>

<ReportErrorModal
	targetKind="entity"
	targetId={entity.id}
	targetLabel={entity.name}
	open={errorModalOpen}
	onClose={() => (errorModalOpen = false)}
/>

<style>
	.co-main {
		padding-top: 36px;
		padding-bottom: 64px;
		display: flex;
		flex-direction: column;
		gap: 40px;
	}

	.muted-13 {
		font-size: 13px;
		color: var(--muted);
	}

	.muted-14 {
		font-size: 14px;
		color: var(--muted);
	}

	/* Header */
	.co-head {
		display: flex;
		flex-direction: column;
		gap: 20px;
	}

	.own-line {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		color: var(--muted);
	}

	.own-label {
		font-weight: 600;
	}

	.crumbs {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px;
	}

	.crumbs li {
		display: inline-flex;
		align-items: center;
		gap: 4px;
	}

	.crumbs a,
	.own-line a {
		color: var(--ink-2);
		font-weight: 600;
		padding: 4px 0;
	}

	.crumb-sep {
		color: var(--control);
		padding: 0 2px;
	}

	.conflict-flag {
		font-size: 11px;
		font-weight: 700;
		padding: 2px 8px;
		border-radius: 999px;
		background: var(--orange-soft);
		color: var(--orange);
		margin-left: 4px;
	}

	.conflict-note {
		margin-top: -10px;
		font-size: 13px;
		color: var(--orange);
		font-weight: 600;
	}

	.name-row {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		justify-content: space-between;
		gap: 16px;
	}

	.name-block {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-width: 0;
	}

	.co-h1 {
		font-size: clamp(34px, 6vw, 52px);
		letter-spacing: -1px;
		line-height: 1;
		overflow-wrap: anywhere;
	}

	.fact-row {
		font-size: 15px;
		color: var(--ink-2);
	}

	.head-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.pill-btn {
		min-height: 44px;
		padding: 0 16px;
		border-radius: 999px;
		display: inline-flex;
		align-items: center;
		font-size: 14px;
		text-decoration: none;
		color: var(--ink);
	}

	.pill-quiet {
		border: 1.5px solid var(--control);
		background: transparent;
	}

	.pill-quiet:hover {
		background: var(--fill);
	}

	.tiles {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 200px), 1fr));
		gap: 14px;
	}

	.tile {
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 16px;
		padding: 16px 18px;
		display: flex;
		flex-direction: column;
		gap: 4px;
		box-shadow: 4px 4px 0 var(--mustard);
		min-width: 0;
	}

	.tile.hot {
		box-shadow: 4px 4px 0 var(--orange-2);
	}

	.tile-label {
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 0.6px;
		text-transform: uppercase;
		color: var(--muted);
	}

	.tile-value {
		font-size: 30px;
		line-height: 1.1;
		overflow-wrap: anywhere;
	}

	.tile-sub {
		font-size: 13px;
		color: var(--ink-2);
		overflow-wrap: anywhere;
	}

	.jumps {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		padding-top: 4px;
	}

	.jumps a {
		min-height: 36px;
		padding: 0 14px;
		border-radius: 999px;
		background: var(--fill);
		display: inline-flex;
		align-items: center;
		font-size: 13px;
		font-weight: 500;
		text-decoration: none;
	}

	.jumps a:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	/* Sections */
	.sec {
		display: flex;
		flex-direction: column;
		gap: 16px;
		scroll-margin-top: 16px;
	}

	.sec-head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
	}

	.sec-h2 {
		font-size: 30px;
	}

	.card-box {
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 16px;
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 6px;
		box-shadow: 4px 4px 0 var(--mustard);
		min-width: 0;
	}

	.card-head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		margin-bottom: 8px;
	}

	.card-head h3 {
		font-size: 17px;
		font-weight: 600;
	}

	/* Companies in the group */
	.units-scroll {
		max-height: 340px;
		overflow-y: auto;
		overscroll-behavior: contain;
		margin: 0 -20px;
		padding: 0 20px;
		border-top: 1px solid var(--fill);
		border-bottom: 1px solid var(--fill);
	}

	.units-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 440px), 1fr));
		column-gap: 40px;
		row-gap: 2px;
		padding: 6px 0;
	}

	.unit {
		display: grid;
		grid-template-columns: minmax(0, 1fr) 120px 32px;
		align-items: center;
		gap: 12px;
		min-height: 52px;
		padding: 6px 10px;
		margin: 0 -10px;
		border: none;
		border-radius: 10px;
		background: transparent;
		text-align: left;
		color: var(--ink);
		text-decoration: none;
	}

	a.unit:hover {
		background: var(--paper);
	}

	a.unit:hover .unit-name {
		text-decoration: underline;
		text-underline-offset: 3px;
	}

	a.unit:focus-visible {
		outline: 2px solid var(--ink);
		outline-offset: -2px;
	}

	.unit-text {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.unit-name {
		font-size: 15px;
		font-weight: 600;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.unit-meta {
		font-size: 12px;
		color: var(--muted);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.unit-bar {
		height: 12px;
		border-radius: 6px;
		background: var(--fill);
		display: flex;
	}

	.unit-bar span {
		border-radius: 6px;
		background: var(--orange);
	}

	.unit-n {
		font-size: 15px;
		font-weight: 600;
		text-align: right;
		font-variant-numeric: tabular-nums;
	}

	.units-line {
		margin-top: 8px;
		font-size: 12px;
		color: var(--muted);
	}

	/* Record by issue */
	.issue-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 320px), 1fr));
		gap: 16px;
	}

	.issue-card {
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 16px;
		box-shadow: 4px 4px 0 var(--mustard);
		padding: 18px;
		display: flex;
		flex-direction: column;
		gap: 12px;
		text-align: left;
		color: var(--ink);
		min-width: 0;
		transition: transform 100ms ease;
	}

	.issue-card:hover {
		background: var(--paper);
	}

	.issue-card:active {
		transform: translate(1px, 1px);
	}

	.issue-card.on {
		background: var(--selected-soft);
		box-shadow: 4px 4px 0 var(--orange);
	}

	.ic-top {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 12px;
		width: 100%;
	}

	.ic-name-block {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.ic-name {
		font-size: 17px;
		font-weight: 600;
	}

	.ic-count {
		font-size: 13px;
		color: var(--ink-2);
	}

	.ic-score-block {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 2px;
		flex: none;
	}

	.ic-score {
		font-size: 28px;
		line-height: 1;
	}

	.ic-verdict {
		font-size: 12px;
		font-weight: 600;
	}

	.ic-bars {
		display: flex;
		align-items: flex-end;
		gap: 4px;
		height: 40px;
		width: 100%;
		border-bottom: 1.5px solid var(--ink);
	}

	.ic-bar {
		flex: 1;
		background: var(--orange-2);
		border-radius: 3px 3px 0 0;
	}

	.ic-bar.zero {
		background: var(--line);
	}

	.ic-axis {
		display: flex;
		justify-content: space-between;
		gap: 8px;
		width: 100%;
		font-size: 11px;
		color: var(--muted);
	}

	.clean-line,
	.empty-note {
		padding: 14px 18px;
		border-radius: 14px;
		border: 1.5px dashed var(--control);
		font-size: 14px;
		line-height: 1.5;
	}

	/* Incidents */
	.result-line {
		font-size: 14px;
		color: var(--ink-2);
	}

	.inc-body {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.controls {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.filter-chip {
		min-height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		font-size: 13px;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		border: 2px solid var(--ink);
		background: var(--ink);
		color: var(--card);
		font-weight: 600;
		max-width: 100%;
	}

	.filter-chip:hover {
		background: var(--ink-2);
	}

	.seg {
		display: inline-flex;
		border: 1.5px solid var(--control);
		border-radius: 999px;
		padding: 3px;
	}

	.seg button {
		min-height: 38px;
		padding: 0 14px;
		border-radius: 999px;
		border: none;
		background: transparent;
		color: var(--ink);
		font-size: 13px;
		font-weight: 500;
	}

	.seg button:hover:not(.on) {
		background: var(--fill);
	}

	.seg button.on {
		background: var(--ink);
		color: var(--card);
	}

	.inc-box {
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 16px;
		box-shadow: 4px 4px 0 var(--mustard);
		max-height: 720px;
		overflow-y: auto;
		overscroll-behavior: contain;
		position: relative;
	}

	.year-head {
		position: sticky;
		top: 0;
		z-index: 1;
		width: 100%;
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 48px;
		padding: 0 20px;
		border: none;
		border-top: 1px solid var(--line);
		background: var(--fill);
		color: var(--ink);
		text-align: left;
	}

	.year-block:first-child .year-head {
		border-top: none;
	}

	.year-num {
		font-size: 18px;
	}

	.year-count {
		font-size: 13px;
		color: var(--ink-2);
	}

	.pen-head {
		position: sticky;
		top: 0;
		z-index: 1;
		padding: 12px 20px;
		background: var(--fill);
		font-size: 13px;
		font-weight: 600;
		color: var(--ink-2);
	}

	.inc-list {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.inc-row {
		display: grid;
		grid-template-columns: 64px minmax(0, 1fr) auto;
		gap: 16px;
		align-items: start;
		padding: 14px 20px;
		border-top: 1px solid var(--fill);
	}

	.inc-row.similar {
		background: rgba(247, 227, 181, 0.35);
	}

	.inc-month {
		font-size: 13px;
		color: var(--muted);
		padding-top: 2px;
	}

	.inc-mid {
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
	}

	.inc-title-line {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.issue-tag {
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.4px;
		text-transform: uppercase;
		padding: 3px 8px;
		border-radius: 6px;
		background: var(--selected-soft);
		color: var(--ink-2);
	}

	.inc-title {
		font-size: 15px;
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.inc-detail {
		font-size: 13px;
		color: var(--ink-2);
		line-height: 1.5;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.inc-detail.open {
		white-space: normal;
		overflow-wrap: anywhere;
	}

	.raw-title {
		display: block;
		margin-top: 6px;
		font-size: 12px;
		color: var(--muted);
		font-family: var(--font-mono);
	}

	.inc-meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 14px;
		font-size: 13px;
		color: var(--muted);
	}

	.who-chip {
		min-height: 28px;
		padding: 0 10px;
		border-radius: 999px;
		border: 1px solid var(--control);
		background: transparent;
		font-size: 12px;
		color: var(--ink);
		max-width: 100%;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.who-chip:hover,
	.who-chip.on {
		background: var(--selected-soft);
		border-color: var(--ink);
	}

	.src-link {
		font-weight: 600;
		padding: 4px 0;
	}

	.text-btn {
		border: none;
		background: none;
		padding: 4px 0;
		font-size: 12px;
		font-weight: 600;
		color: var(--ink-2);
		text-decoration: underline;
	}

	.similar-btn {
		min-height: 28px;
		padding: 0 10px;
		border-radius: 999px;
		border: 1.5px dashed var(--control);
		background: transparent;
		font-size: 12px;
		font-weight: 600;
		color: var(--ink);
	}

	.similar-btn:hover {
		background: var(--selected-soft);
	}

	.inc-right {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 6px;
		text-align: right;
	}

	.status {
		font-size: 12px;
		font-weight: 600;
		padding: 3px 10px;
		border-radius: 999px;
		white-space: nowrap;
	}

	.st-found {
		background: var(--rust-soft);
		color: var(--rust);
	}

	.st-settled {
		background: var(--orange-soft);
		color: var(--orange);
	}

	.st-charged {
		background: var(--fill);
		color: var(--ink-2);
	}

	.st-alleged {
		background: #efe6d2;
		color: var(--ink-2);
	}

	.st-closed {
		background: transparent;
		border: 1px solid var(--line);
		color: var(--muted);
	}

	.inc-pen {
		font-size: 15px;
		font-weight: 600;
		white-space: nowrap;
	}

	.inc-empty {
		padding: 28px 20px;
		font-size: 15px;
		color: var(--ink-2);
	}

	.inc-frame {
		position: relative;
	}

	/* The outgoing rows fade back while their replacements load, so the wait reads as
	   "updating" rather than as a list that might be the answer. */
	.inc-box > :global(*) {
		transition: opacity 0.2s ease;
	}

	.inc-box.is-stale > :global(*) {
		opacity: 0.45;
	}

	/* A slim track inset from the rounded corners, with a segment in the site's stripe
	   colours sliding across it. */
	.inc-busy {
		position: absolute;
		top: 6px;
		left: 18px;
		right: 18px;
		height: 4px;
		border-radius: 999px;
		background: var(--line-soft);
		overflow: hidden;
		pointer-events: none;
		z-index: 2;
		animation: inc-busy-in 0.2s ease-out;
	}

	.inc-busy.at-bottom {
		top: auto;
		bottom: 6px;
	}

	.inc-busy span {
		position: absolute;
		inset: 0 auto 0 0;
		width: 35%;
		border-radius: inherit;
		background: linear-gradient(90deg, var(--mustard), var(--orange-2), var(--orange));
		animation: inc-busy-slide 1.1s ease-in-out infinite;
	}

	@keyframes inc-busy-in {
		from {
			opacity: 0;
		}
	}

	@keyframes inc-busy-slide {
		from {
			transform: translateX(-100%);
		}
		to {
			transform: translateX(290%);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.inc-busy span {
			animation: none;
			width: 100%;
			opacity: 0.6;
		}
	}

	.sentinel {
		height: 1px;
	}

	.inc-more {
		font-size: 13px;
		text-align: center;
	}

	/* Politics and context */
	.pol-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 440px), 1fr));
		gap: 20px;
		align-items: stretch;
		scroll-margin-top: 16px;
	}

	.pol-card {
		gap: 14px;
	}

	.card-h2 {
		font-size: 24px;
	}

	.party-bar-wrap {
		position: relative;
	}

	.party-bar {
		display: flex;
		height: 16px;
		border-radius: 8px;
		overflow: hidden;
		border: 1.5px solid var(--ink);
	}

	.party-bar span {
		cursor: pointer;
	}

	/* The pointed-at segment keeps its colour and gains an inset rim, so the card and
	   the stripe it describes are unmistakably the same one. */
	.party-bar span.lit {
		box-shadow: inset 0 0 0 2px var(--ink);
	}

	.party-bar .rep,
	.party-swatch.rep {
		background: var(--control);
	}

	.party-bar .dem,
	.party-swatch.dem {
		background: var(--mustard-soft);
	}

	.party-bar .oth,
	.party-swatch.oth {
		background: var(--fill);
	}

	.party-bar .dem,
	.party-bar .oth {
		border-left: 2px solid var(--card);
	}

	.party-swatch {
		width: 10px;
		height: 10px;
		flex: none;
		border-radius: 3px;
		border: 1.5px solid var(--ink);
	}

	/* Matches the alignment map's hover card, which is the same gesture answering the
	   same question one page over. */
	.party-tip {
		position: absolute;
		bottom: calc(100% + 8px);
		z-index: 3;
		display: inline-flex;
		align-items: center;
		gap: 7px;
		padding: 6px 9px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		border-radius: 8px;
		font-size: 12px;
		white-space: nowrap;
		pointer-events: none;
	}

	.party-tip.start {
		left: 0;
	}

	.party-tip.mid {
		left: 50%;
		transform: translateX(-50%);
	}

	.party-tip.end {
		right: 0;
	}

	.party-legend {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		gap: 4px 12px;
		font-size: 14px;
	}

	.lobby-line {
		font-size: 14px;
		padding-top: 10px;
		border-top: 1px solid var(--fill);
	}

	.card-link {
		font-size: 14px;
		font-weight: 600;
		padding: 6px 0;
		margin-top: auto;
	}

	.kv {
		display: flex;
		justify-content: space-between;
		gap: 12px;
		font-size: 14px;
		padding: 8px 0;
		border-top: 1px solid var(--fill);
	}

	.card-foot {
		margin-top: auto;
	}

	.cert-block {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding-top: 8px;
	}

	/* Footer */
	.co-foot {
		display: flex;
		flex-wrap: wrap;
		gap: 8px 24px;
		font-size: 14px;
		padding-top: 16px;
		border-top: 2px solid var(--ink);
	}

	.foot-link {
		padding: 8px 0;
		background: none;
		border: none;
		font-size: 14px;
		color: var(--ink);
		text-decoration: underline;
		text-decoration-thickness: 1.5px;
		text-underline-offset: 3px;
	}

	.foot-link:hover {
		color: var(--orange);
	}

	.foot-muted {
		padding: 8px 0;
		color: var(--muted);
	}

	/* Small screens, down to 390px */
	@media (max-width: 560px) {
		.co-main {
			gap: 32px;
		}

		.unit {
			grid-template-columns: minmax(0, 1fr) 56px 32px;
			gap: 8px;
		}

		.inc-row {
			grid-template-columns: 44px minmax(0, 1fr);
			gap: 10px;
			padding: 14px 14px;
		}

		.inc-right {
			grid-column: 2;
			flex-direction: row;
			align-items: center;
			justify-content: flex-start;
			gap: 10px;
		}

		.year-head {
			padding: 0 14px;
		}

		.sec-h2 {
			font-size: 26px;
		}

		.tile-value {
			font-size: 26px;
		}
	}
</style>
