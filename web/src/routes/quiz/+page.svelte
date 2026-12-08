<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { createBrowserApi } from '$lib/api/client';
	import { humanizeIssue } from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const DRAFT_KEY = 'ce_quiz_draft_v2';

	type GroupLevel = 0 | 1 | 2 | 3; // 0=Not really, 1=Somewhat, 2=A lot, 3=Dealbreaker
	type SubLevel = 0 | 1 | 2; // 0=Some (0.33), 1=A lot (1), 2=Dealbreaker (1+db)
	type PoliticsChoice = '' | 'none' | 'DEM' | 'REP' | 'BOTH';
	type Usage = 'daily' | 'weekly' | 'monthly' | 'rarely';

	interface SearchCandidate {
		entity_id: string;
		kind: string;
		name: string;
		country?: string | null;
		match_confidence: number;
	}

	interface PickedItem {
		id: string;
		raw_input: string;
		entity_id: string | null;
		name: string;
		chain: string;
		usage: Usage;
		unresolved?: boolean;
		candidates?: SearchCandidate[];
	}

	const GROUP_DEFS = [
		{ id: 'labor', name: 'Labor' },
		{ id: 'env', name: 'Environment' },
		{ id: 'consumer', name: 'Consumers' },
		{ id: 'gov', name: 'Governance' },
		{ id: 'hr', name: 'Human rights' },
		{ id: 'animals', name: 'Animals' }
	] as const;

	const GROUP_LABELS = ['Not really', 'Somewhat', 'A lot', 'Dealbreaker'] as const;
	const SUB_LABELS = ['Some', 'A lot', 'Dealbreaker'] as const;
	const USAGE_LEVELS: { value: Usage; label: string }[] = [
		{ value: 'daily', label: 'Daily' },
		{ value: 'weekly', label: 'Weekly' },
		{ value: 'monthly', label: 'Monthly' },
		{ value: 'rarely', label: 'Rarely' }
	];

	// Group leaf issues by top-level prefix
	let leavesByGroup = $derived.by(() => {
		const map: Record<string, typeof data.issues> = {};
		for (const g of GROUP_DEFS) map[g.id] = [];
		for (const iss of data.issues) {
			if (!iss.parent_code) continue;
			const grp = iss.code.split('.')[0];
			if (map[grp]) map[grp].push(iss);
		}
		return map;
	});

	let strongGroups = $derived.by(() => {
		const out: Record<string, boolean> = {};
		for (const g of GROUP_DEFS) {
			const leaves = leavesByGroup[g.id] ?? [];
			out[g.id] = leaves.some((iss) => Boolean(iss.covered_in_v1));
		}
		return out;
	});

	let topCategories = $derived.by(() => {
		const leaves = data.categories.filter((c) => c.parent_code);
		return leaves.length > 0 ? leaves.slice(0, 40) : data.categories.slice(0, 40);
	});

	// Quiz state
	let step = $state<1 | 2 | 3 | 4 | 5 | 6>(1);
	let groupPicks = $state<Record<string, GroupLevel>>({
		labor: 2,
		env: 2,
		consumer: 1,
		gov: 1,
		hr: 1,
		animals: 0
	});
	let subPicks = $state<Record<string, SubLevel>>({});
	let expandedGroup = $state<string | null>(null);
	let politics = $state<PoliticsChoice>('');
	let selectedCats = $state<Record<string, boolean>>({});
	let items = $state<PickedItem[]>([]);

	// Typeahead state (Step 4 & inline edit in Step 5)
	let searchQuery = $state('');
	let searchResults = $state<SearchCandidate[]>([]);
	let searching = $state(false);
	let searchTimer: ReturnType<typeof setTimeout> | undefined;

	let editingItemId = $state<string | null>(null);
	let editSearchQuery = $state('');
	let editSearchResults = $state<SearchCandidate[]>([]);
	let editTimer: ReturnType<typeof setTimeout> | undefined;

	// Submit / Step 6 state
	let submitting = $state(false);
	let submitError = $state('');
	let createdProfileId = $state<string | null>(null);
	let copied = $state(false);

	function hydrateFromExisting() {
		const prof = data.existingProfile;
		if (!prof) return;
		step = 2;

		const weights = prof.issue_weights ?? {};
		const dbs = new Set(prof.dealbreakers ?? []);
		const nextGroups: Record<string, GroupLevel> = {};
		const nextSubs: Record<string, SubLevel> = {};

		for (const g of GROUP_DEFS) {
			const leaves = leavesByGroup[g.id] ?? [];
			let maxW = 0;
			let hasDb = false;
			for (const lf of leaves) {
				const w = weights[lf.code] ?? 0;
				if (w > maxW) maxW = w;
				if (dbs.has(lf.code)) {
					hasDb = true;
					nextSubs[lf.code] = 2;
				} else if (w >= 0.8) {
					nextSubs[lf.code] = 1;
				} else if (w > 0) {
					nextSubs[lf.code] = 0;
				}
			}
			if (hasDb) nextGroups[g.id] = 3;
			else if (maxW >= 0.8) nextGroups[g.id] = 2;
			else if (maxW > 0) nextGroups[g.id] = 1;
			else nextGroups[g.id] = 0;
		}
		groupPicks = nextGroups;
		subPicks = nextSubs;

		const opp = prof.political_prefs?.oppose_parties ?? [];
		if (opp.includes('DEM') && opp.includes('REP')) politics = 'BOTH';
		else if (opp.includes('DEM')) politics = 'DEM';
		else if (opp.includes('REP')) politics = 'REP';
		else politics = 'none';

		items = (prof.items ?? []).map((it, idx) => ({
			id: `existing-${idx}`,
			raw_input: it.raw_input ?? '',
			entity_id: it.entity_id ?? null,
			name: it.raw_input ?? '',
			chain: it.entity_id ? data.existingChains[it.entity_id] || '' : '',
			usage: (it.usage as Usage) || 'weekly',
			unresolved: !it.entity_id
		}));
	}

	onMount(() => {
		if (data.existingProfile) {
			hydrateFromExisting();
			return;
		}
		try {
			const raw = localStorage.getItem(DRAFT_KEY);
			if (raw) {
				const parsed = JSON.parse(raw);
				if (parsed.step && parsed.step >= 1 && parsed.step <= 5) step = parsed.step;
				if (parsed.groupPicks) groupPicks = { ...groupPicks, ...parsed.groupPicks };
				if (parsed.subPicks) subPicks = parsed.subPicks;
				if (typeof parsed.politics === 'string') politics = parsed.politics;
				if (parsed.selectedCats) selectedCats = parsed.selectedCats;
				if (Array.isArray(parsed.items)) items = parsed.items;
			}
		} catch {
			// localStorage unavailable or corrupted; ignore gracefully (spec v2 §C.1)
		}
	});

	function persistDraft() {
		if (data.editId) return;
		try {
			localStorage.setItem(
				DRAFT_KEY,
				JSON.stringify({
					step: step <= 5 ? step : 5,
					groupPicks,
					subPicks,
					politics,
					selectedCats,
					items
				})
			);
		} catch {
			// Ignore storage quota / private-browsing errors
		}
	}

	function setStep(next: 1 | 2 | 3 | 4 | 5 | 6) {
		step = next;
		persistDraft();
	}

	function pickGroupLevel(groupId: string, level: GroupLevel) {
		groupPicks = { ...groupPicks, [groupId]: level };
		const leaves = leavesByGroup[groupId] ?? [];
		const nextSubs = { ...subPicks };
		for (const lf of leaves) {
			if (level === 0) {
				delete nextSubs[lf.code];
			} else if (level === 1) {
				nextSubs[lf.code] = 0;
			} else if (level === 2) {
				nextSubs[lf.code] = 1;
			} else if (level === 3) {
				nextSubs[lf.code] = 2;
			}
		}
		subPicks = nextSubs;
		if (level >= 2 && leaves.length > 1) {
			expandedGroup = groupId;
		} else if (expandedGroup === groupId) {
			expandedGroup = null;
		}
		persistDraft();
	}

	function pickSubLevel(code: string, level: SubLevel) {
		subPicks = { ...subPicks, [code]: level };
		persistDraft();
	}

	function pickPolitics(choice: PoliticsChoice) {
		politics = choice;
		persistDraft();
	}

	function toggleCategory(catName: string) {
		const next = !selectedCats[catName];
		selectedCats = { ...selectedCats, [catName]: next };
		persistDraft();
	}

	function onSearchInput() {
		const q = searchQuery.trim();
		if (searchTimer) clearTimeout(searchTimer);
		if (q.length < 2) {
			searchResults = [];
			searching = false;
			return;
		}
		searching = true;
		searchTimer = setTimeout(async () => {
			try {
				const api = createBrowserApi();
				const { data: res } = await api.GET('/v1/search', {
					params: { query: { q, limit: 8 } }
				});
				searchResults = (res?.results as SearchCandidate[] | undefined) ?? [];
			} catch {
				searchResults = [];
			} finally {
				searching = false;
			}
		}, 150);
	}

	async function fetchChainLabel(entityId: string, fallbackName: string): Promise<string> {
		try {
			const api = createBrowserApi();
			const { data: lin } = await api.GET('/v1/entities/{id}/lineage', {
				params: { path: { id: entityId } }
			});
			const steps = lin?.lineage ?? [];
			if (steps.length > 1) {
				return steps.map((s) => s.name).join(' → ');
			}
			if (steps.length === 1) return steps[0].name;
		} catch {
			// Fallback to entity name
		}
		return fallbackName;
	}

	async function addCandidate(cand: SearchCandidate) {
		if (items.some((it) => it.entity_id === cand.entity_id)) {
			searchQuery = '';
			searchResults = [];
			return;
		}
		const id = `item-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
		const newItem: PickedItem = {
			id,
			raw_input: cand.name,
			entity_id: cand.entity_id,
			name: cand.name,
			chain: cand.kind === 'company' ? cand.name : 'Tracing ownership…',
			usage: 'daily',
			unresolved: false
		};
		items = [...items, newItem];
		searchQuery = '';
		searchResults = [];
		persistDraft();

		const chain = await fetchChainLabel(cand.entity_id, cand.name);
		items = items.map((it) => (it.id === id ? { ...it, chain } : it));
		persistDraft();
	}

	function addFreeText() {
		const raw = searchQuery.trim();
		if (!raw) return;
		if (items.some((it) => it.raw_input.toLowerCase() === raw.toLowerCase())) {
			searchQuery = '';
			searchResults = [];
			return;
		}
		const id = `free-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
		items = [
			...items,
			{
				id,
				raw_input: raw,
				entity_id: null,
				name: raw,
				chain: '',
				usage: 'weekly',
				unresolved: true
			}
		];
		searchQuery = '';
		searchResults = [];
		persistDraft();
	}

	function removeItem(id: string) {
		items = items.filter((it) => it.id !== id);
		persistDraft();
	}

	function setItemUsage(id: string, usage: Usage) {
		items = items.map((it) => (it.id === id ? { ...it, usage } : it));
		persistDraft();
	}

	function startInlineEdit(it: PickedItem) {
		editingItemId = it.id;
		editSearchQuery = it.raw_input;
		editSearchResults = [];
		onEditSearchInput();
	}

	function onEditSearchInput() {
		const q = editSearchQuery.trim();
		if (editTimer) clearTimeout(editTimer);
		if (q.length < 2) {
			editSearchResults = [];
			return;
		}
		editTimer = setTimeout(async () => {
			try {
				const api = createBrowserApi();
				const { data: res } = await api.GET('/v1/search', {
					params: { query: { q, limit: 6 } }
				});
				editSearchResults = (res?.results as SearchCandidate[] | undefined) ?? [];
			} catch {
				editSearchResults = [];
			}
		}, 150);
	}

	async function replaceItemWithCandidate(itemId: string, cand: SearchCandidate) {
		const chain = await fetchChainLabel(cand.entity_id, cand.name);
		items = items.map((it) =>
			it.id === itemId
				? {
						...it,
						entity_id: cand.entity_id,
						name: cand.name,
						chain,
						unresolved: false,
						candidates: undefined
					}
				: it
		);
		editingItemId = null;
		editSearchResults = [];
		persistDraft();
	}

	function buildProfilePayload() {
		const issue_weights: Record<string, number> = {};
		const dealbreakers: string[] = [];

		for (const g of GROUP_DEFS) {
			const level = groupPicks[g.id] ?? 0;
			const leaves = leavesByGroup[g.id] ?? [];
			for (const lf of leaves) {
				if (level === 0) continue;
				const sub = subPicks[lf.code];
				if (sub !== undefined) {
					issue_weights[lf.code] = sub === 0 ? 0.33 : 1;
					if (sub === 2) dealbreakers.push(lf.code);
				} else {
					issue_weights[lf.code] = level === 1 ? 0.33 : 1;
					if (level === 3) dealbreakers.push(lf.code);
				}
			}
		}

		// Ensure at least one weight is set so the API never rejects an all-zero quiz.
		if (Object.keys(issue_weights).length === 0) {
			for (const iss of data.issues) {
				if (iss.parent_code && iss.polarity === 'harm') {
					issue_weights[iss.code] = 0.33;
				}
			}
		}

		let political_prefs: { oppose_parties: string[] } | null = null;
		if (politics === 'DEM') political_prefs = { oppose_parties: ['DEM'] };
		else if (politics === 'REP') political_prefs = { oppose_parties: ['REP'] };
		else if (politics === 'BOTH') political_prefs = { oppose_parties: ['DEM', 'REP'] };

		return {
			issue_weights,
			dealbreakers,
			political_prefs,
			items: items.map((it) => ({
				raw_input: it.raw_input,
				entity_id: it.entity_id,
				usage: it.usage
			}))
		};
	}

	async function submitQuiz() {
		submitError = '';
		submitting = true;
		try {
			const api = createBrowserApi();
			const payload = buildProfilePayload();

			if (data.editId) {
				const { data: res, error } = await api.PATCH('/v1/profiles/{id}', {
					params: { path: { id: data.editId } },
					body: payload
				});
				if (error || !res?.profile?.id) {
					submitError = error?.detail || 'Could not update your profile.';
					return;
				}
				await goto(`/r/${res.profile.id}`);
				return;
			}

			const { data: res, error } = await api.POST('/v1/profiles', {
				body: payload
			});
			if (error || !res?.profile?.id) {
				submitError = error?.detail || 'Could not build your report. Please check your answers.';
				return;
			}
			createdProfileId = res.profile.id;
			try {
				localStorage.removeItem(DRAFT_KEY);
			} catch {
				// Ignore
			}
			step = 6;
		} catch {
			submitError = 'Network error while saving your profile.';
		} finally {
			submitting = false;
		}
	}

	let topValuePills = $derived.by(() => {
		const pills: { label: string; dealbreaker: boolean }[] = [];
		for (const g of GROUP_DEFS) {
			const lvl = groupPicks[g.id] ?? 0;
			if (lvl === 3) pills.push({ label: `${g.name} · dealbreaker`, dealbreaker: true });
			else if (lvl === 2) pills.push({ label: g.name, dealbreaker: false });
		}
		return pills;
	});

	let reportUrl = $derived(
		createdProfileId
			? `${typeof window !== 'undefined' ? window.location.origin : ''}/r/${createdProfileId}`
			: ''
	);

	async function copyReportLink() {
		if (!reportUrl) return;
		try {
			await navigator.clipboard.writeText(reportUrl);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			// Fallback: select input
		}
	}

	let progressPct = $derived(Math.round((step / 6) * 100));
</script>

<svelte:head>
	<title>Quiz — Corpoethics</title>
	<meta
		name="description"
		content="Tell us what you care about and which brands you use. We trace who owns them and check their public enforcement records."
	/>
</svelte:head>

<div class="quiz-shell">
	<main id="main-content" class="quiz-frame">
		{#if step === 1}
			<!-- Step 1: Intro -->
			<div class="quiz-brand-row">
				<a href="/" class="quiz-brand">corpoethics</a>
			</div>

			<div class="intro-body">
				<div class="eyebrow">A 5-minute quiz</div>
				<h1 class="intro-title">Who’s really behind the stuff you buy?</h1>
				<p class="intro-copy">
					Tell us what you care about and which brands you use. We’ll trace who owns them and check
					their public enforcement records.
				</p>

				<ul class="intro-points">
					<li>
						<svg
							width="22"
							height="22"
							viewBox="0 0 24 24"
							fill="none"
							stroke="var(--accent)"
							stroke-width="2"
							stroke-linecap="round"
							stroke-linejoin="round"
							aria-hidden="true"
						>
							<circle cx="12" cy="12" r="9" />
							<path d="M12 7v5l3 2" />
						</svg>
						<span>About 5 minutes, six short steps.</span>
					</li>
					<li>
						<svg
							width="22"
							height="22"
							viewBox="0 0 24 24"
							fill="none"
							stroke="var(--accent)"
							stroke-width="2"
							stroke-linecap="round"
							stroke-linejoin="round"
							aria-hidden="true"
						>
							<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1" />
							<path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" />
						</svg>
						<span>No account. Your report lives at a private link.</span>
					</li>
					<li>
						<svg
							width="22"
							height="22"
							viewBox="0 0 24 24"
							fill="none"
							stroke="var(--warn)"
							stroke-width="2"
							stroke-linecap="round"
							stroke-linejoin="round"
							aria-hidden="true"
						>
							<path d="M12 3l10 18H2z" />
							<path d="M12 10v5M12 18h.01" />
						</svg>
						<span>Some issues have limited data. We’ll always say so instead of guessing.</span>
					</li>
				</ul>
			</div>

			<div class="intro-actions">
				<button type="button" class="btn btn-primary btn-lg full" onclick={() => setStep(2)}>
					Start the quiz
				</button>
				<a href="/about" class="subtle-link">How scores work</a>
			</div>
		{:else}
			<!-- Progress header for Steps 2-6 -->
			<div class="step-header">
				{#if step < 6}
					<button
						type="button"
						class="back-btn"
						aria-label="Back"
						onclick={() => setStep((step - 1) as 1 | 2 | 3 | 4 | 5)}
					>
						<svg
							width="20"
							height="20"
							viewBox="0 0 24 24"
							fill="none"
							stroke="currentColor"
							stroke-width="2"
							stroke-linecap="round"
							stroke-linejoin="round"
							aria-hidden="true"
						>
							<path d="M15 18l-6-6 6-6" />
						</svg>
					</button>
				{/if}
				<div class="progress-wrap">
					<div class="step-label">
						Step {step} of 6{step === 3 ? ' · Optional' : ''}
					</div>
					<div
						class="progress-track"
						role="progressbar"
						aria-valuenow={step}
						aria-valuemin={1}
						aria-valuemax={6}
					>
						<div class="progress-fill" style="width: {progressPct}%"></div>
					</div>
				</div>
			</div>

			{#if step === 2}
				<!-- Step 2: Values -->
				<div class="step-title-block">
					<h1>What matters to you?</h1>
					<p>Pick how much each one counts. “A lot” or “Dealbreaker” opens the details.</p>
				</div>

				<div class="group-list">
					{#each GROUP_DEFS as g (g.id)}
						{@const lvl = groupPicks[g.id] ?? 0}
						{@const leaves = leavesByGroup[g.id] ?? []}
						{@const isOpen = expandedGroup === g.id && leaves.length > 1}
						<div class="card group-card" class:group-open={isOpen}>
							<div class="group-top">
								<button
									type="button"
									class="group-name-btn"
									aria-expanded={isOpen}
									onclick={() => {
										if (leaves.length > 1) {
											expandedGroup = isOpen ? null : g.id;
										}
									}}
								>
									<span>{g.name}</span>
								</button>
								<span
									class="chip"
									class:chip-strong={strongGroups[g.id]}
									class:chip-limited={!strongGroups[g.id]}
								>
									{strongGroups[g.id] ? 'Strong data' : 'Limited data'}
								</span>
							</div>

							<div class="level-grid" role="group" aria-label={g.name}>
								{#each GROUP_LABELS as label, idx (label)}
									{@const active = lvl === idx}
									{@const isDeal = idx === 3}
									<button
										type="button"
										class="level-btn"
										class:active-teal={active && !isDeal}
										class:active-deal={active && isDeal}
										aria-pressed={active}
										onclick={() => pickGroupLevel(g.id, idx as GroupLevel)}
									>
										{label}
									</button>
								{/each}
							</div>

							{#if isOpen}
								<div class="sub-list">
									{#each leaves as lf (lf.code)}
										{@const sub = subPicks[lf.code] ?? (lvl === 3 ? 2 : 1)}
										<div class="sub-row">
											<div class="sub-name">{lf.name || humanizeIssue(lf.code)}</div>
											<div class="sub-grid" role="group" aria-label={lf.name}>
												{#each SUB_LABELS as slabel, sidx (slabel)}
													{@const sactive = sub === sidx}
													{@const sdeal = sidx === 2}
													<button
														type="button"
														class="sub-btn"
														class:active-teal={sactive && !sdeal}
														class:active-deal={sactive && sdeal}
														aria-pressed={sactive}
														onclick={() => pickSubLevel(lf.code, sidx as SubLevel)}
													>
														{slabel}
													</button>
												{/each}
											</div>
										</div>
									{/each}
								</div>
							{/if}
						</div>
					{/each}
				</div>

				<button type="button" class="btn btn-primary btn-lg full mt-14" onclick={() => setStep(3)}>
					Continue
				</button>
			{:else if step === 3}
				<!-- Step 3: Politics (optional) -->
				<div class="step-title-block">
					<h1>Political spending</h1>
					<p>
						Companies give money to political parties through PACs. Do you want us to flag when the
						companies you use fund a party you oppose?
					</p>
				</div>

				<fieldset class="radio-fieldset">
					<legend class="sr-only">Which party, if any, do you oppose?</legend>
					{#each [
						{ value: 'none', label: 'No, leave politics out' },
						{ value: 'DEM', label: 'Flag money to the Democratic Party' },
						{ value: 'REP', label: 'Flag money to the Republican Party' },
						{ value: 'BOTH', label: 'Flag money to both parties' }
					] as opt (opt.value)}
						{@const selected = politics === opt.value}
						<button
							type="button"
							role="radio"
							aria-checked={selected}
							class="radio-card"
							class:radio-selected={selected}
							onclick={() => pickPolitics(opt.value as PoliticsChoice)}
						>
							<span class="radio-ring" class:on={selected}>
								{#if selected}<span class="radio-dot"></span>{/if}
							</span>
							<span class="radio-label">{opt.label}</span>
						</button>
					{/each}
				</fieldset>

				<div class="info-note">
					<svg
						width="18"
						height="18"
						viewBox="0 0 24 24"
						fill="none"
						stroke="var(--ink-secondary)"
						stroke-width="2"
						stroke-linecap="round"
						aria-hidden="true"
					>
						<circle cx="12" cy="12" r="9" />
						<path d="M12 11v6M12 7.5h.01" />
					</svg>
					<div>
						We show these as dollar amounts from FEC filings. We never score a party as good or bad,
						and this doesn’t change your other results.
					</div>
				</div>

				<div class="spacer"></div>
				<div class="split-actions">
					<button
						type="button"
						class="btn btn-outline btn-lg"
						onclick={() => {
							pickPolitics('none');
							setStep(4);
						}}
					>
						Skip
					</button>
					<button type="button" class="btn btn-primary btn-lg grow-2" onclick={() => setStep(4)}>
						Continue
					</button>
				</div>
			{:else if step === 4}
				<!-- Step 4: Your stuff -->
				<div class="step-title-block">
					<h1>What do you use?</h1>
					<p>Add the brands you buy, and how often. We’ll trace who owns them.</p>
				</div>

				{#if topCategories.length > 0}
					<div class="cat-strip" role="group" aria-label="Everyday categories">
						{#each topCategories as cat (cat.code)}
							{@const on = Boolean(selectedCats[cat.name])}
							<button
								type="button"
								class="cat-pill"
								class:on
								aria-pressed={on}
								onclick={() => toggleCategory(cat.name)}
							>
								{cat.name}
							</button>
						{/each}
					</div>
				{/if}

				<div class="search-field">
					<label for="quiz-add-brand" class="small-label">Add a brand or product</label>
					<div class="add-input-box">
						<svg
							width="18"
							height="18"
							viewBox="0 0 24 24"
							fill="none"
							stroke="var(--ink-muted)"
							stroke-width="2"
							stroke-linecap="round"
							aria-hidden="true"
						>
							<circle cx="11" cy="11" r="7" />
							<path d="M20 20l-3.5-3.5" />
						</svg>
						<input
							id="quiz-add-brand"
							type="search"
							autocomplete="off"
							placeholder="e.g. your coffee, phone, bank"
							bind:value={searchQuery}
							oninput={onSearchInput}
							onkeydown={(e) => {
								if (e.key === 'Enter') {
									e.preventDefault();
									if (searchResults.length > 0) addCandidate(searchResults[0]);
									else addFreeText();
								}
							}}
						/>
						{#if searchQuery.trim()}
							<button type="button" class="add-raw-btn" onclick={addFreeText}>Add</button>
						{/if}
					</div>

					{#if searchResults.length > 0 || (searchQuery.trim().length >= 2 && !searching)}
						<div class="typeahead-list card" role="listbox" aria-label="Brand suggestions">
							{#each searchResults as cand (cand.entity_id)}
								<button
									type="button"
									class="typeahead-row"
									role="option"
									aria-selected="false"
									onclick={() => addCandidate(cand)}
								>
									<span class="ta-name">{cand.name}</span>
									<span class="ta-meta">{cand.kind}{cand.country ? ` · ${cand.country}` : ''}</span>
								</button>
							{/each}
							<button type="button" class="typeahead-row typeahead-raw" onclick={addFreeText}>
								Add “{searchQuery.trim()}” as typed
							</button>
						</div>
					{/if}
				</div>

				<div class="list-head">
					<span class="small-label">Your list</span>
					<span class="count-txt">{items.length} {items.length === 1 ? 'item' : 'items'}</span>
				</div>

				<div class="picked-list">
					{#if items.length === 0}
						<div class="empty-picks">
							Search above to add a few everyday brands you buy. You can add as few as one or up to
							30+.
						</div>
					{:else}
						{#each items as it (it.id)}
							{#if it.unresolved}
								<div class="unresolved-card">
									<div class="picked-info">
										<div class="picked-name">{it.name}</div>
										<div class="unresolved-note">
											We couldn’t find this yet. We’ll keep it and look again.
										</div>
									</div>
									<button
										type="button"
										class="icon-btn"
										aria-label="Remove {it.name}"
										onclick={() => removeItem(it.id)}
									>
										<svg
											width="18"
											height="18"
											viewBox="0 0 24 24"
											fill="none"
											stroke="currentColor"
											stroke-width="2"
											stroke-linecap="round"
											aria-hidden="true"
										>
											<path d="M6 6l12 12M18 6L6 18" />
										</svg>
									</button>
								</div>
							{:else}
								<div class="card picked-card">
									<div class="picked-top">
										<div class="picked-info">
											<div class="picked-name">{it.name}</div>
											<div class="picked-chain">{it.chain}</div>
										</div>
										<button
											type="button"
											class="icon-btn"
											aria-label="Remove {it.name}"
											onclick={() => removeItem(it.id)}
										>
											<svg
												width="18"
												height="18"
												viewBox="0 0 24 24"
												fill="none"
												stroke="currentColor"
												stroke-width="2"
												stroke-linecap="round"
												aria-hidden="true"
											>
												<path d="M6 6l12 12M18 6L6 18" />
											</svg>
										</button>
									</div>
									<div class="level-grid" role="group" aria-label="Usage frequency for {it.name}">
										{#each USAGE_LEVELS as u (u.value)}
											<button
												type="button"
												class="level-btn"
												class:active-teal={it.usage === u.value}
												aria-pressed={it.usage === u.value}
												onclick={() => setItemUsage(it.id, u.value)}
											>
												{u.label}
											</button>
										{/each}
									</div>
								</div>
							{/if}
						{/each}
					{/if}
				</div>

				<button
					type="button"
					class="btn btn-primary btn-lg full mt-14"
					disabled={items.length === 0}
					onclick={() => setStep(5)}
				>
					Check my list
				</button>
			{:else if step === 5}
				<!-- Step 5: Check -->
				<div class="step-title-block">
					<h1>Does this look right?</h1>
					<p>Check who we think owns each one. Fix anything that’s off.</p>
				</div>

				<div class="check-list">
					{#each items as it (it.id)}
						<div class="card check-card" class:check-warn={it.unresolved}>
							<div class="check-row">
								{#if !it.unresolved}
									<svg
										width="18"
										height="18"
										viewBox="0 0 24 24"
										fill="none"
										stroke="var(--accent)"
										stroke-width="2.5"
										stroke-linecap="round"
										stroke-linejoin="round"
										aria-hidden="true"
									>
										<path d="M5 12l5 5 9-10" />
									</svg>
								{/if}
								<div class="picked-info">
									<div class="picked-name">{it.name}</div>
									<div class="picked-chain">
										{it.unresolved
											? 'Unmatched — we will keep it and look again'
											: it.chain || it.name}
									</div>
								</div>
								<button
									type="button"
									class="change-btn"
									onclick={() =>
										editingItemId === it.id ? (editingItemId = null) : startInlineEdit(it)}
								>
									{editingItemId === it.id ? 'Cancel' : 'Change'}
								</button>
							</div>

							{#if editingItemId === it.id}
								<div class="inline-fix">
									<input
										type="search"
										aria-label="Search replacement for {it.name}"
										bind:value={editSearchQuery}
										oninput={onEditSearchInput}
										placeholder="Search for the right brand or company…"
									/>
									{#if editSearchResults.length > 0}
										<div class="fix-options">
											{#each editSearchResults as cand (cand.entity_id)}
												<button
													type="button"
													class="fix-opt"
													onclick={() => replaceItemWithCandidate(it.id, cand)}
												>
													<strong>{cand.name}</strong>
													<span>{cand.kind}{cand.country ? ` · ${cand.country}` : ''}</span>
												</button>
											{/each}
										</div>
									{/if}
								</div>
							{/if}
						</div>
					{/each}
				</div>

				{#if topValuePills.length > 0}
					<div class="summary-values">
						<div class="small-label">You care most about</div>
						<div class="pill-wrap">
							{#each topValuePills as p (p.label)}
								<span
									class="chip"
									class:chip-limited={p.dealbreaker}
									class:chip-strong={!p.dealbreaker}
								>
									{p.label}
								</span>
							{/each}
						</div>
					</div>
				{/if}

				{#if submitError}
					<div class="err-box" role="alert">{submitError}</div>
				{/if}

				<div class="spacer"></div>
				<button
					type="button"
					class="btn btn-primary btn-lg full"
					disabled={submitting}
					onclick={submitQuiz}
				>
					{submitting
						? 'Building your report…'
						: data.editId
							? 'Save changes and update report'
							: 'See my report'}
				</button>
			{:else if step === 6}
				<!-- Step 6: Report ready -->
				<div class="ready-body">
					<div class="ready-check" aria-hidden="true">
						<svg
							width="28"
							height="28"
							viewBox="0 0 24 24"
							fill="none"
							stroke="var(--accent)"
							stroke-width="2.5"
							stroke-linecap="round"
							stroke-linejoin="round"
						>
							<path d="M5 12l5 5 9-10" />
						</svg>
					</div>
					<h1 class="ready-title">Your report is ready</h1>
					<p class="intro-copy">
						Save this link. There’s no account, so it’s the only way back to your report.
					</p>

					<div class="link-box">
						<label for="private-link" class="small-label">Your private link</label>
						<div class="link-row">
							<input id="private-link" readonly value={reportUrl} />
							<button type="button" class="btn btn-dark" onclick={copyReportLink}>
								{copied ? 'Copied' : 'Copy'}
							</button>
						</div>
					</div>

					<p class="retention-note">
						Reports nobody opens for 12 months are deleted. You can delete yours any time from the
						report.
					</p>
				</div>

				<a href="/r/{createdProfileId}" class="btn btn-primary btn-lg full">Open my report</a>
			{/if}
		{/if}
	</main>
</div>

<style>
	.quiz-shell {
		min-height: 100vh;
		display: flex;
		justify-content: center;
		padding: 16px 16px 28px;
	}

	.quiz-frame {
		width: 100%;
		max-width: var(--max-w-quiz);
		display: flex;
		flex-direction: column;
		min-height: calc(100vh - 44px);
	}

	.quiz-brand-row {
		padding: 8px 0 12px;
	}

	.quiz-brand {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 20px;
		letter-spacing: -0.3px;
		color: var(--ink);
		text-decoration: none;
	}

	.intro-body {
		flex: 1;
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 20px;
		padding-block: 20px;
	}

	.eyebrow {
		font-size: 13px;
		font-weight: 600;
		letter-spacing: 0.6px;
		text-transform: uppercase;
		color: var(--accent);
	}

	.intro-title {
		font-size: clamp(32px, 8vw, 42px);
		line-height: 1.05;
		letter-spacing: -1px;
	}

	.intro-copy {
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink-secondary);
	}

	.intro-points {
		list-style: none;
		padding: 0;
		margin: 6px 0 0;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.intro-points li {
		display: flex;
		gap: 12px;
		align-items: flex-start;
		font-size: 15px;
		line-height: 1.4;
	}

	.intro-points svg {
		flex: none;
		margin-top: 1px;
	}

	.intro-actions {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.subtle-link {
		height: 44px;
		display: flex;
		align-items: center;
		justify-content: center;
		font-size: 14px;
		font-weight: 500;
		text-decoration: none;
	}

	.step-header {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 44px;
	}

	.back-btn {
		width: 44px;
		height: 44px;
		border: none;
		border-radius: 10px;
		background: transparent;
		display: flex;
		align-items: center;
		justify-content: center;
		color: var(--ink);
		flex: none;
	}

	.back-btn:hover {
		background: var(--bg-subtle);
	}

	.progress-wrap {
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.step-label {
		font-size: 12px;
		font-weight: 500;
		color: var(--ink-muted);
	}

	.progress-track {
		height: 4px;
		background: var(--border);
		border-radius: 2px;
		overflow: hidden;
	}

	.progress-fill {
		height: 100%;
		background: var(--accent);
		border-radius: 2px;
		transition: width 160ms ease;
	}

	.step-title-block {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 14px 0;
	}

	.step-title-block h1 {
		font-size: 28px;
		line-height: 1.1;
		letter-spacing: -0.5px;
	}

	.step-title-block p {
		font-size: 14px;
		line-height: 1.45;
		color: var(--ink-muted);
	}

	.group-list {
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.group-card {
		border-radius: 12px;
		padding: 10px 10px 10px 12px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.group-card.group-open {
		border-color: var(--accent);
		border-width: 1.5px;
	}

	.group-top {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.group-name-btn {
		border: none;
		background: transparent;
		padding: 2px 0;
		font-size: 15px;
		font-weight: 600;
		text-align: left;
	}

	.level-grid {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		gap: 4px;
	}

	.level-btn,
	.sub-btn {
		min-height: 44px;
		border-radius: 8px;
		border: 1px solid var(--border-strong);
		background: var(--surface);
		color: var(--ink);
		font-size: 12px;
		font-weight: 600;
		padding: 0 4px;
	}

	.level-btn.active-teal,
	.sub-btn.active-teal {
		background: var(--accent);
		border-color: var(--accent);
		color: #ffffff;
	}

	.level-btn.active-deal,
	.sub-btn.active-deal {
		background: var(--warn);
		border-color: var(--warn);
		color: #ffffff;
	}

	.sub-list {
		border-top: 1px solid var(--divider);
		padding-top: 8px;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.sub-row {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.sub-name {
		width: 128px;
		font-size: 13px;
		font-weight: 500;
		line-height: 1.25;
		flex: none;
	}

	.sub-grid {
		flex: 1;
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 4px;
	}

	.sub-btn {
		font-size: 11px;
	}

	.radio-fieldset {
		border: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.radio-card {
		min-height: 56px;
		border-radius: 12px;
		border: 1.5px solid var(--border);
		background: var(--surface);
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 10px 14px;
		text-align: left;
		color: var(--ink);
	}

	.radio-card.radio-selected {
		background: var(--accent-tint);
		border-color: var(--accent);
	}

	.radio-ring {
		width: 20px;
		height: 20px;
		border-radius: 50%;
		border: 2px solid var(--ink-faint);
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
	}

	.radio-ring.on {
		border-color: var(--accent);
	}

	.radio-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		background: var(--accent);
	}

	.radio-label {
		font-size: 15px;
		font-weight: 500;
	}

	.info-note {
		display: flex;
		gap: 10px;
		align-items: flex-start;
		margin-top: 16px;
		padding: 12px;
		background: var(--bg-subtle);
		border-radius: 12px;
		font-size: 13px;
		line-height: 1.45;
		color: var(--ink-secondary);
	}

	.info-note svg {
		flex: none;
		margin-top: 2px;
	}

	.cat-strip {
		display: flex;
		gap: 6px;
		overflow-x: auto;
		padding-bottom: 4px;
	}

	.cat-pill {
		flex: none;
		height: 40px;
		padding: 0 14px;
		border-radius: var(--radius-pill);
		border: 1px solid var(--border-strong);
		background: var(--surface);
		color: var(--ink);
		font-size: 13px;
		font-weight: 500;
	}

	.cat-pill.on {
		background: var(--invert-bg);
		border-color: var(--invert-bg);
		color: var(--invert-fg);
	}

	.search-field {
		margin-top: 10px;
		display: flex;
		flex-direction: column;
		gap: 6px;
		position: relative;
	}

	.small-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--ink-muted);
	}

	.add-input-box {
		height: 48px;
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 0 8px 0 12px;
		background: var(--surface);
		border: 1.5px solid var(--accent);
		border-radius: 12px;
	}

	.add-input-box input {
		flex: 1;
		min-width: 0;
		border: none;
		outline: none;
		box-shadow: none;
		background: transparent;
		font-size: 15px;
	}

	.add-raw-btn {
		height: 34px;
		padding: 0 12px;
		border: none;
		border-radius: 8px;
		background: var(--accent);
		color: #ffffff;
		font-size: 13px;
		font-weight: 600;
	}

	.typeahead-list {
		overflow: hidden;
		border-radius: 12px;
		border-color: var(--accent);
	}

	.typeahead-row {
		width: 100%;
		padding: 10px 14px;
		border: none;
		border-bottom: 1px solid var(--divider);
		background: var(--surface);
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 10px;
		text-align: left;
		font-size: 14px;
	}

	.typeahead-row:last-child {
		border-bottom: none;
	}

	.typeahead-row:hover {
		background: var(--accent-tint);
	}

	.ta-name {
		font-weight: 600;
	}

	.ta-meta {
		font-size: 12px;
		color: var(--ink-muted);
	}

	.typeahead-raw {
		color: var(--accent);
		font-weight: 600;
	}

	.list-head {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		margin-top: 12px;
	}

	.count-txt {
		font-size: 12px;
		color: var(--ink-muted);
	}

	.picked-list {
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 8px;
		margin-top: 6px;
	}

	.empty-picks {
		padding: 18px;
		border: 1px dashed var(--border-dashed);
		border-radius: 12px;
		font-size: 14px;
		color: var(--ink-muted);
		text-align: center;
	}

	.picked-card {
		border-radius: 12px;
		padding: 8px 8px 8px 12px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.picked-top {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 44px;
	}

	.picked-info {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.picked-name {
		font-size: 15px;
		font-weight: 600;
	}

	.picked-chain {
		font-size: 12px;
		color: var(--ink-muted);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.unresolved-card {
		border: 1px dashed var(--border-dashed);
		border-radius: 12px;
		padding: 8px 8px 8px 12px;
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.unresolved-note {
		font-size: 12px;
		line-height: 1.35;
		color: var(--warn-ink);
	}

	.icon-btn {
		width: 44px;
		height: 44px;
		border: none;
		border-radius: 8px;
		background: transparent;
		color: var(--ink-muted);
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
	}

	.check-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.check-card {
		border-radius: 12px;
		padding: 6px 6px 6px 12px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.check-card.check-warn {
		border-color: var(--warn);
		border-width: 1.5px;
	}

	.check-row {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 44px;
	}

	.change-btn {
		height: 44px;
		padding: 0 12px;
		border: none;
		background: transparent;
		color: var(--accent);
		font-size: 13px;
		font-weight: 600;
		flex: none;
	}

	.inline-fix {
		padding: 4px 6px 8px 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.inline-fix input {
		height: 42px;
		padding: 0 12px;
		border-radius: 10px;
		border: 1px solid var(--border-strong);
		background: var(--surface);
		font-size: 14px;
	}

	.fix-options {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.fix-opt {
		min-height: 44px;
		padding: 6px 12px;
		border-radius: 10px;
		border: 1px solid var(--border);
		background: var(--bg-subtle);
		text-align: left;
		display: flex;
		flex-direction: column;
		gap: 2px;
		font-size: 13px;
	}

	.fix-opt span {
		font-size: 12px;
		color: var(--ink-muted);
	}

	.summary-values {
		margin-top: 14px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.pill-wrap {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.ready-body {
		flex: 1;
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 18px;
		padding-block: 24px;
	}

	.ready-check {
		width: 56px;
		height: 56px;
		border-radius: 50%;
		background: var(--accent-soft);
		display: flex;
		align-items: center;
		justify-content: center;
	}

	.ready-title {
		font-size: 34px;
		line-height: 1.1;
		letter-spacing: -0.8px;
	}

	.link-box {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.link-row {
		display: flex;
		gap: 8px;
	}

	.link-row input {
		flex: 1;
		min-width: 0;
		height: 48px;
		border: 1px solid var(--border-strong);
		border-radius: 10px;
		padding: 0 12px;
		font-size: 14px;
		background: var(--surface);
	}

	.retention-note {
		font-size: 13px;
		line-height: 1.45;
		color: var(--ink-muted);
	}

	.err-box {
		margin-top: 12px;
		padding: 10px 14px;
		border-radius: 10px;
		background: var(--danger-soft);
		color: var(--danger-ink);
		font-size: 14px;
	}

	.spacer {
		flex: 1;
		min-height: 16px;
	}

	.split-actions {
		display: flex;
		gap: 8px;
	}

	.split-actions > .btn {
		flex: 1;
	}

	.split-actions > .grow-2 {
		flex: 2;
	}

	.full {
		width: 100%;
	}

	.mt-14 {
		margin-top: 14px;
	}
</style>
