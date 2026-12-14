<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { goto, pushState, replaceState } from '$app/navigation';
	import { browser } from '$app/environment';
	import { createBrowserApi } from '$lib/api/client';
	import {
		formatDefaultLabel,
		getEditToken,
		isStorageAvailable,
		saveReport
	} from '$lib/reports';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	type Mode = 'values' | 'politics' | 'both';
	type Length = 'short' | 'medium' | 'long';
	type Usage = 'daily' | 'weekly' | 'monthly' | 'rarely';
	type Step = 'start' | 'stuff' | 'values' | 'top3' | 'politics' | 'check' | 'done';
	type BillVote = 'yea' | 'nay' | 'unsure';

	interface QuizCase {
		id: string;
		headline: string;
		status_label: string;
		source_url: string;
		kind: 'incident' | 'metric';
	}

	interface QuizIssue {
		issue_code: string;
		label: string;
		plain: string;
		rank: number;
		lists: ('short' | 'medium' | 'long')[];
		case: QuizCase;
	}

	interface QuizBill {
		id: string;
		title: string;
		plain: string;
		topic: string;
		axis: 'economy' | 'choices';
		lists: ('short' | 'medium' | 'long')[];
	}

	interface Candidate {
		entity_id: string;
		name: string;
		kind: string;
		match_confidence: number;
		chain?: string;
	}

	interface DraftItem {
		id: string;
		raw_input: string;
		entity_id: string | null;
		name: string;
		chain: string;
		usage: Usage;
		candidates?: Candidate[];
	}

	const DRAFT_KEY = 'corpoethics.quiz.draft.v4';
	const LEGACY_DRAFT_KEY = 'corpoethics.quiz.draft.v3';

	let quizData = $state(data.quiz);
	let quizSeed = $state<number>(data.quiz.seed ?? Math.floor(Math.random() * 1_000_000) + 1);

	const valuesAvailable = $derived(Boolean(quizData.values?.available) && (quizData.values?.issues?.length ?? 0) > 0);
	const politicsAvailable = $derived(Boolean(quizData.politics?.available) && (quizData.politics?.bills?.length ?? 0) > 0);
	const allValuesIssues = $derived((quizData.values?.issues ?? []) as QuizIssue[]);
	const allPoliticsBills = $derived((quizData.politics?.bills ?? []) as QuizBill[]);

	let mode = $state<Mode>('both');
	let length = $state<Length>('medium');
	let step = $state<Step>('start');

	let valuesAnswers = $state<Record<string, number>>({});
	let valuesTop = $state<string[]>([]);
	let politicsAnswers = $state<Record<string, BillVote>>({});
	let items = $state<DraftItem[]>([]);
	let draftReady = $state(false);
	let isMobile = $state(false);
	let qIndex = $state(0);

	// Edit mode state
	let editMode = $state(false);
	let editId = $state<string | null>(null);
	let editToken = $state<string | null>(null);
	let editLoadError = $state('');
	let editLegacyNotice = $state('');
	let loadingEdit = $state(false);

	// Stuff step search & category state
	let searchQuery = $state('');
	let searchResults = $state<Candidate[]>([]);
	let searching = $state(false);
	let selectedCat = $state<string>('');
	let catResults = $state<Candidate[]>([]);
	let loadingCat = $state(false);
	let searchTimer: ReturnType<typeof setTimeout> | null = null;

	// Check step inline entity changer
	let changingItemId = $state<string | null>(null);
	let changeQuery = $state('');
	let changeResults = $state<Candidate[]>([]);
	let submitting = $state(false);
	let submitError = $state('');

	// Done step state
	let createdProfileId = $state('');
	let createdEditToken = $state('');
	let savedOnDevice = $state(true);
	let copiedShare = $state(false);
	let copiedEdit = $state(false);

	let itemSeq = 0;
	function makeItemId(): string {
		if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
			return crypto.randomUUID();
		}
		itemSeq += 1;
		return `item-${Date.now()}-${itemSeq}-${Math.random().toString(36).slice(2, 8)}`;
	}

	const valueChoices: [number, string][] = [
		[0, 'Not much'],
		[1, 'It bothers me'],
		[2, 'It bothers me a lot']
	];

	const billChoices: [BillVote, string][] = [
		['yea', 'Yes'],
		['nay', 'No'],
		['unsure', 'Not sure']
	];

	const usageOptions: { id: Usage; label: string }[] = [
		{ id: 'daily', label: 'Daily' },
		{ id: 'weekly', label: 'Weekly' },
		{ id: 'monthly', label: 'Monthly' },
		{ id: 'rarely', label: 'Rarely' }
	];

	// Only top-level categories with at least one tagged entity (spec v7 §7).
	const topCategories = $derived(
		(data.categories ?? []).filter(
			(c: { parent_code?: string | null; entity_count?: number }) =>
				!c.parent_code && (c.entity_count ?? 0) > 0
		)
	);

	const activeValuesIssues = $derived(
		allValuesIssues.filter((q) => q.lists.includes(length))
	);
	const activePoliticsBills = $derived(
		allPoliticsBills.filter((b) => b.lists.includes(length))
	);

	const aLotIssues = $derived(
		activeValuesIssues.filter((q) => valuesAnswers[q.issue_code] === 2)
	);
	const needsTop3 = $derived(
		(mode === 'values' || mode === 'both') && aLotIssues.length >= 4
	);

	const valuesAnsweredCount = $derived(
		activeValuesIssues.filter((q) => valuesAnswers[q.issue_code] !== undefined).length
	);
	const politicsAnsweredCount = $derived(
		activePoliticsBills.filter((b) => politicsAnswers[b.id] !== undefined).length
	);
	const allValuesAnswered = $derived(
		activeValuesIssues.length > 0 && valuesAnsweredCount === activeValuesIssues.length
	);
	const allPoliticsAnswered = $derived(
		activePoliticsBills.length > 0 && politicsAnsweredCount === activePoliticsBills.length
	);

	const unansweredNewCount = $derived.by(() => {
		let n = 0;
		if (mode === 'values' || mode === 'both') {
			n += activeValuesIssues.length - valuesAnsweredCount;
		}
		if (mode === 'politics' || mode === 'both') {
			n += activePoliticsBills.length - politicsAnsweredCount;
		}
		return n;
	});

	// Step order (spec v7 §1): start -> stuff -> values -> [top3] -> politics -> check -> done
	const stepFlow = $derived.by<Step[]>(() => {
		const list: Step[] = ['start', 'stuff'];
		if (mode === 'values' || mode === 'both') {
			list.push('values');
			if (needsTop3) list.push('top3');
		}
		if (mode === 'politics' || mode === 'both') {
			list.push('politics');
		}
		list.push('check', 'done');
		return list;
	});

	const progressSteps = $derived<Step[]>(stepFlow.filter((s) => s !== 'start' && s !== 'done'));
	const currentProgressIdx = $derived(progressSteps.indexOf(step));

	const matchedItems = $derived(items.filter((i) => i.entity_id !== null));
	const ambiguousItems = $derived(
		items.filter((i) => i.entity_id === null && (i.candidates?.length ?? 0) > 0)
	);
	const unmatchedItems = $derived(
		items.filter((i) => i.entity_id === null && (i.candidates?.length ?? 0) === 0)
	);

	function ultimateParentFromChain(chain: string): string {
		if (!chain) return '';
		const parts = chain.split(/\s*(?:→|->)\s*/).filter(Boolean);
		return parts.length > 1 ? parts[parts.length - 1] : '';
	}

	function nextStepOf(cur: Step): Step {
		const idx = stepFlow.indexOf(cur);
		if (idx >= 0 && idx + 1 < stepFlow.length) return stepFlow[idx + 1];
		return 'check';
	}

	function prevStepOf(cur: Step): Step {
		const idx = stepFlow.indexOf(cur);
		if (idx > 0) return stepFlow[idx - 1];
		return 'start';
	}

	function syncURL(targetStep: Step, q = 0, push = true) {
		if (!browser) return;
		const u = new URL(window.location.href);
		u.searchParams.set('step', targetStep);
		if ((targetStep === 'values' || targetStep === 'politics') && isMobile) {
			u.searchParams.set('q', String(q));
		} else {
			u.searchParams.delete('q');
		}
		const fn = push ? pushState : replaceState;
		try {
			fn(u.pathname + u.search, { step: targetStep, q });
		} catch {
			// ignore in test environments
		}
	}

	async function goStep(target: Step, q = 0, push = true) {
		step = target;
		qIndex = q;
		syncURL(target, q, push);
		await tick();
		if (browser) window.scrollTo({ top: 0, behavior: 'instant' as ScrollBehavior });
	}

	function goBack() {
		if (isMobile && (step === 'values' || step === 'politics') && qIndex > 0) {
			goStep(step, qIndex - 1, true);
			return;
		}
		const prev = prevStepOf(step);
		if (isMobile && prev === 'values') {
			goStep('values', Math.max(0, activeValuesIssues.length - 1), true);
			return;
		}
		if (isMobile && prev === 'politics') {
			goStep('politics', Math.max(0, activePoliticsBills.length - 1), true);
			return;
		}
		goStep(prev, 0, true);
	}

	function persistDraft() {
		if (!browser || !draftReady || editMode) return;
		try {
			localStorage.setItem(
				DRAFT_KEY,
				JSON.stringify({
					quizSeed,
					mode,
					length,
					valuesAnswers,
					valuesTop,
					politicsAnswers,
					items
				})
			);
		} catch {
			// storage full or unavailable
		}
	}

	$effect(() => {
		// Re-run whenever draft fields change
		void quizSeed;
		void mode;
		void length;
		void valuesAnswers;
		void valuesTop;
		void politicsAnswers;
		void items;
		persistDraft();
	});

	async function fetchQuizForSeed(s: number) {
		const api = createBrowserApi();
		const res = await api.GET('/v1/quiz', { params: { query: { seed: s } } });
		if (res.data) {
			quizData = res.data;
		}
	}

	onMount(async () => {
		const mq = window.matchMedia('(max-width: 720px)');
		isMobile = mq.matches;
		mq.addEventListener('change', (e) => {
			isMobile = e.matches;
		});

		// Discard legacy v3 draft with no message (spec v7 §1).
		try {
			localStorage.removeItem(LEGACY_DRAFT_KEY);
		} catch {
			// ignore
		}

		// Choose default valid mode based on what's available.
		if (valuesAvailable && politicsAvailable) mode = 'both';
		else if (valuesAvailable) mode = 'values';
		else if (politicsAvailable) mode = 'politics';

		window.addEventListener('popstate', (ev) => {
			const st = ev.state as { step?: Step; q?: number } | null;
			if (st?.step) {
				step = st.step;
				qIndex = st.q ?? 0;
			}
		});

		if (data.editId) {
			editId = data.editId;
			editMode = true;
			await loadExistingProfile(data.editId);
			draftReady = true;
			return;
		}

		// Restore v4 draft if present.
		try {
			const raw = localStorage.getItem(DRAFT_KEY);
			if (raw) {
				const d = JSON.parse(raw);
				if (typeof d.quizSeed === 'number' && d.quizSeed > 0) {
					quizSeed = d.quizSeed;
					if (quizSeed !== quizData.seed) {
						await fetchQuizForSeed(quizSeed);
					}
				}
				if (d.mode === 'values' || d.mode === 'politics' || d.mode === 'both') mode = d.mode;
				if (d.length === 'short' || d.length === 'medium' || d.length === 'long') length = d.length;
				if (d.valuesAnswers && typeof d.valuesAnswers === 'object') valuesAnswers = d.valuesAnswers;
				if (Array.isArray(d.valuesTop)) valuesTop = d.valuesTop;
				if (d.politicsAnswers && typeof d.politicsAnswers === 'object') politicsAnswers = d.politicsAnswers;
				if (Array.isArray(d.items)) items = d.items;
			}
		} catch {
			// ignore malformed draft
		}

		// Honor deep-link ?step=...&q=...
		const params = new URLSearchParams(window.location.search);
		const urlStep = params.get('step') as Step | null;
		const urlQ = Number(params.get('q') ?? '0');
		if (urlStep && stepFlow.includes(urlStep) && urlStep !== 'done') {
			step = urlStep;
			qIndex = Number.isFinite(urlQ) && urlQ >= 0 ? urlQ : 0;
		}
		draftReady = true;
	});

	async function loadExistingProfile(id: string) {
		loadingEdit = true;
		editLoadError = '';
		editLegacyNotice = '';
		const tok = getEditToken(id);
		if (!tok) {
			editLoadError = 'No edit key found on this device for this report.';
			loadingEdit = false;
			return;
		}
		editToken = tok;
		try {
			const api = createBrowserApi();
			const res = await api.GET('/v1/profiles/{id}', {
				params: { path: { id }, header: { 'X-Edit-Token': tok } }
			});
			if (res.error || !res.data?.profile) {
				editLoadError = 'Could not load this report for editing.';
				loadingEdit = false;
				return;
			}
			const p = res.data.profile;
			if (p.mode === 'values' || p.mode === 'politics' || p.mode === 'both') mode = p.mode;
			if (p.length === 'short' || p.length === 'medium' || p.length === 'long') length = p.length;

			// Keep products in both v3 and v4 edits.
			items = (p.items ?? []).map((it) => ({
				id: makeItemId(),
				raw_input: it.raw_input ?? '',
				entity_id: it.entity_id ?? null,
				name: it.raw_input ?? '',
				chain: '',
				usage: (it.usage as Usage) || 'weekly'
			}));

			if ((p.quiz_version ?? 3) < 4) {
				// Spec v7 §5.1: editing a v3 profile keeps products, clears answers, shows note.
				valuesAnswers = {};
				valuesTop = [];
				politicsAnswers = {};
				editLegacyNotice =
					'The quiz has changed since you took it, so your answers need redoing. Your products are kept.';
				step = 'start';
			} else {
				if (typeof p.quiz_seed === 'number' && p.quiz_seed > 0) {
					quizSeed = p.quiz_seed;
					await fetchQuizForSeed(quizSeed);
				}
				valuesAnswers = (p.values_answers as Record<string, number>) ?? {};
				valuesTop = Array.isArray(p.values_top) ? p.values_top : [];
				politicsAnswers = (p.politics_answers as Record<string, BillVote>) ?? {};
				step = 'check';
			}
		} catch {
			editLoadError = 'Network error loading your report.';
		} finally {
			loadingEdit = false;
		}
	}

	function answerIssue(issueCode: string, val: number) {
		valuesAnswers = { ...valuesAnswers, [issueCode]: val };
		// Drop from valuesTop if no longer "a lot"
		if (val !== 2 && valuesTop.includes(issueCode)) {
			valuesTop = valuesTop.filter((c) => c !== issueCode);
		}
		if (isMobile) {
			if (qIndex + 1 < activeValuesIssues.length) {
				goStep('values', qIndex + 1, true);
			} else {
				goStep(nextStepOf('values'), 0, true);
			}
		}
	}

	function toggleTop3(issueCode: string) {
		if (valuesTop.includes(issueCode)) {
			valuesTop = valuesTop.filter((c) => c !== issueCode);
		} else if (valuesTop.length < 3) {
			valuesTop = [...valuesTop, issueCode];
		}
	}

	function answerBill(billId: string, vote: BillVote) {
		politicsAnswers = { ...politicsAnswers, [billId]: vote };
		if (isMobile) {
			if (qIndex + 1 < activePoliticsBills.length) {
				goStep('politics', qIndex + 1, true);
			} else {
				goStep(nextStepOf('politics'), 0, true);
			}
		}
	}

	function onSearchInput(q: string) {
		searchQuery = q;
		if (searchTimer) clearTimeout(searchTimer);
		if (!q.trim()) {
			searchResults = [];
			return;
		}
		searchTimer = setTimeout(async () => {
			searching = true;
			try {
				const api = createBrowserApi();
				const res = await api.GET('/v1/search', { params: { query: { q: q.trim(), limit: 8 } } });
				searchResults = (res.data?.results ?? []) as Candidate[];
			} finally {
				searching = false;
			}
		}, 180);
	}

	async function browseCategory(code: string) {
		if (selectedCat === code) {
			selectedCat = '';
			catResults = [];
			return;
		}
		selectedCat = code;
		loadingCat = true;
		try {
			const api = createBrowserApi();
			const res = await api.GET('/v1/categories/{code}/entities', {
				params: { path: { code }, query: { limit: 24 } }
			});
			catResults = (res.data?.results ?? []) as Candidate[];
		} finally {
			loadingCat = false;
		}
	}

	function addCandidate(c: Candidate) {
		if (items.length >= 100) return;
		if (items.some((i) => i.entity_id === c.entity_id)) return;
		items = [
			...items,
			{
				id: makeItemId(),
				raw_input: c.name,
				entity_id: c.entity_id,
				name: c.name,
				chain: c.chain ?? '',
				usage: 'weekly'
			}
		];
		searchQuery = '';
		searchResults = [];
	}

	async function addFreeText() {
		const raw = searchQuery.trim();
		if (!raw || items.length >= 100) return;
		const api = createBrowserApi();
		let cands: Candidate[] = [];
		try {
			const res = await api.GET('/v1/search', { params: { query: { q: raw, limit: 5 } } });
			cands = (res.data?.results ?? []) as Candidate[];
		} catch {
			// keep empty candidates
		}
		const auto =
			cands.length > 0 && cands[0].match_confidence >= 0.9 ? cands[0] : null;
		items = [
			...items,
			{
				id: makeItemId(),
				raw_input: raw,
				entity_id: auto ? auto.entity_id : null,
				name: auto ? auto.name : raw,
				chain: auto?.chain ?? '',
				usage: 'weekly',
				candidates: auto ? undefined : cands
			}
		];
		searchQuery = '';
		searchResults = [];
	}

	function setItemUsage(id: string, u: Usage) {
		items = items.map((i) => (i.id === id ? { ...i, usage: u } : i));
	}

	function removeItem(id: string) {
		items = items.filter((i) => i.id !== id);
	}

	function pickItemCandidate(id: string, c: Candidate) {
		items = items.map((i) =>
			i.id === id
				? { ...i, entity_id: c.entity_id, name: c.name, chain: c.chain ?? '', candidates: undefined }
				: i
		);
		changingItemId = null;
	}

	async function searchForChange(q: string) {
		changeQuery = q;
		if (!q.trim()) {
			changeResults = [];
			return;
		}
		const api = createBrowserApi();
		const res = await api.GET('/v1/search', { params: { query: { q: q.trim(), limit: 6 } } });
		changeResults = (res.data?.results ?? []) as Candidate[];
	}

	async function submitQuiz() {
		submitting = true;
		submitError = '';
		try {
			const api = createBrowserApi();
			const valAnsPayload: Record<string, number> = {};
			const valCasesPayload: Record<string, string> = {};
			if (mode === 'values' || mode === 'both') {
				for (const q of activeValuesIssues) {
					if (valuesAnswers[q.issue_code] !== undefined) {
						valAnsPayload[q.issue_code] = valuesAnswers[q.issue_code];
						valCasesPayload[q.issue_code] = q.case.id;
					}
				}
			}
			const polAnsPayload: Record<string, BillVote> = {};
			if (mode === 'politics' || mode === 'both') {
				for (const b of activePoliticsBills) {
					if (politicsAnswers[b.id] !== undefined) {
						polAnsPayload[b.id] = politicsAnswers[b.id];
					}
				}
			}
			const topPayload = needsTop3
				? valuesTop.filter((c) => valAnsPayload[c] === 2).slice(0, 3)
				: [];

			const body = {
				quiz_version: 4,
				mode,
				length,
				quiz_seed: quizSeed,
				values_answers: mode === 'politics' ? undefined : valAnsPayload,
				values_top: topPayload.length > 0 ? topPayload : undefined,
				values_cases: mode === 'politics' ? undefined : valCasesPayload,
				politics_answers: mode === 'values' ? undefined : polAnsPayload,
				replace_items: editMode,
				items: items.map((i) => ({
					raw_input: i.raw_input,
					entity_id: i.entity_id,
					usage: i.usage
				}))
			};

			if (editMode && editId && editToken) {
				const res = await api.PATCH('/v1/profiles/{id}', {
					params: { path: { id: editId }, header: { 'X-Edit-Token': editToken } },
					body
				});
				if (res.error || !res.data?.profile) {
					submitError = res.error?.detail || 'Could not save your changes.';
					return;
				}
				createdProfileId = editId;
				createdEditToken = editToken;
				await goStep('done', 0, true);
			} else {
				const res = await api.POST('/v1/profiles', { body });
				if (res.error || !res.data?.profile) {
					submitError = res.error?.detail || 'Could not create your report.';
					return;
				}
				createdProfileId = res.data.profile.id;
				createdEditToken = res.data.edit_token ?? '';
				savedOnDevice = isStorageAvailable();
				if (savedOnDevice && createdEditToken) {
					const nowIso = new Date().toISOString();
					saveReport({
						id: createdProfileId,
						edit_token: createdEditToken,
						label: formatDefaultLabel(items.map((i) => i.name)),
						mode,
						length,
						created_at: nowIso,
						updated_at: nowIso
					});
				}
				try {
					localStorage.removeItem(DRAFT_KEY);
				} catch {
					// ignore
				}
				await goStep('done', 0, true);
			}
		} catch {
			submitError = 'Network error while building your report.';
		} finally {
			submitting = false;
		}
	}

	async function copyText(text: string, which: 'share' | 'edit') {
		if (!browser) return;
		try {
			await navigator.clipboard.writeText(text);
			if (which === 'share') {
				copiedShare = true;
				setTimeout(() => (copiedShare = false), 2000);
			} else {
				copiedEdit = true;
				setTimeout(() => (copiedEdit = false), 2000);
			}
		} catch {
			// ignore
		}
	}

	const shareURL = $derived(
		browser && createdProfileId ? `${window.location.origin}/r/${createdProfileId}` : ''
	);
	const editURL = $derived(
		browser && createdProfileId && createdEditToken
			? `${window.location.origin}/r/${createdProfileId}#edit=${createdEditToken}`
			: ''
	);
</script>

<svelte:head>
	<title>Quiz — Corpoethics</title>
</svelte:head>

<div class="quiz-shell">
	{#if step !== 'start' && step !== 'done'}
		<nav class="progress-bar" aria-label="Quiz progress">
			{#each progressSteps as ps, idx}
				<button
					type="button"
					class="prog-seg"
					class:active={idx === currentProgressIdx}
					class:done={idx < currentProgressIdx}
					onclick={() => goStep(ps, 0, true)}
				>
					<span class="prog-num">{idx + 1}</span>
					<span class="prog-label">
						{#if ps === 'stuff'}Your stuff
						{:else if ps === 'values'}Values
						{:else if ps === 'top3'}Top 3
						{:else if ps === 'politics'}Votes
						{:else}Check{/if}
					</span>
				</button>
			{/each}
		</nav>
	{/if}

	{#if loadingEdit}
		<section class="panel"><p>Loading your saved quiz…</p></section>
	{:else if editLoadError}
		<section class="panel">
			<h2>Can't edit this report</h2>
			<p>{editLoadError}</p>
			<a class="btn primary" href="/quiz">Start a new quiz</a>
		</section>
	{:else if step === 'start'}
		<section class="panel" data-testid="quiz-start">
			<p class="eyebrow">Corpoethics · Quiz</p>
			<h1>See who's behind the things you buy</h1>
			<p class="lede">
				Start with a few brands or products you actually use. Then we'll ask about real corporate cases
				and real votes in Congress—only on issues where we have records.
			</p>

			{#if editLegacyNotice}
				<p class="notice" data-testid="legacy-edit-notice">{editLegacyNotice}</p>
			{/if}

			{#if !valuesAvailable && !politicsAvailable}
				<p class="notice">
					Both Values and Politics are temporarily unavailable while data refreshes. Please check back soon.
				</p>
			{:else}
				<fieldset class="choice-group">
					<legend>What do you want to check?</legend>
					<div class="choice-grid">
						{#if valuesAvailable && politicsAvailable}
							<button
								type="button"
								class="choice-card"
								class:selected={mode === 'both'}
								onclick={() => (mode = 'both')}
							>
								<strong>Values &amp; Politics</strong>
								<span>Corporate records plus congressional vote alignment</span>
							</button>
						{/if}
						<button
							type="button"
							class="choice-card"
							class:selected={mode === 'values'}
							disabled={!valuesAvailable}
							onclick={() => (mode = 'values')}
						>
							<strong>Values only</strong>
							<span>
								{#if valuesAvailable}
									Real corporate cases &amp; public records
								{:else}
									Temporarily unavailable
								{/if}
							</span>
						</button>
						<button
							type="button"
							class="choice-card"
							class:selected={mode === 'politics'}
							disabled={!politicsAvailable}
							onclick={() => (mode = 'politics')}
						>
							<strong>Politics only</strong>
							<span>
								{#if politicsAvailable}
									Real votes in Congress vs. PAC giving
								{:else}
									Temporarily unavailable
								{/if}
							</span>
						</button>
					</div>
				</fieldset>

				<fieldset class="choice-group">
					<legend>How long?</legend>
					<div class="choice-grid three">
						{#each (['short', 'medium', 'long'] as Length[]) as len}
							{@const vCnt = quizData.values?.counts?.[len] ?? 0}
							{@const pCnt = quizData.politics?.counts?.[len] ?? 0}
							<button
								type="button"
								class="choice-card"
								class:selected={length === len}
								onclick={() => (length = len)}
							>
								<strong class="cap">{len}</strong>
								<span>
									{#if mode === 'values'}{vCnt} issues
									{:else if mode === 'politics'}{pCnt} bills
									{:else}{vCnt} issues · {pCnt} bills{/if}
								</span>
							</button>
						{/each}
					</div>
				</fieldset>

				<div class="step-actions">
					<button type="button" class="btn primary" onclick={() => goStep('stuff', 0, true)}>
						Start with your stuff →
					</button>
				</div>
			{/if}
		</section>
	{:else if step === 'stuff'}
		<section class="panel" data-testid="quiz-stuff">
			<p class="eyebrow">Step 1 · Your stuff</p>
			<h2>What brands or products do you buy?</h2>
			<p class="lede">
				Add a few brands, stores, or products you use regularly. We'll trace who owns them and check
				what's on record.
			</p>

			<div class="search-row">
				<input
					type="search"
					placeholder="Search a brand or company (e.g. Tide, Trader Joe's, Nike)…"
					value={searchQuery}
					oninput={(e) => onSearchInput((e.target as HTMLInputElement).value)}
					onkeydown={(e) => {
						if (e.key === 'Enter') {
							e.preventDefault();
							addFreeText();
						}
					}}
				/>
				<button type="button" class="btn" onclick={addFreeText} disabled={!searchQuery.trim()}>
					Add
				</button>
			</div>

			{#if searching}
				<p class="muted">Searching…</p>
			{:else if searchResults.length > 0}
				<ul class="cand-list">
					{#each searchResults as c}
						<li>
							<button type="button" class="cand-btn" onclick={() => addCandidate(c)}>
								<span class="cand-name">{c.name}</span>
								{#if c.chain}<span class="cand-chain">{c.chain}</span>{/if}
							</button>
						</li>
					{/each}
				</ul>
			{/if}

			{#if topCategories.length > 0}
				<div class="cat-bar">
					<span class="cat-label">Browse:</span>
					{#each topCategories as cat}
						<button
							type="button"
							class="chip"
							class:selected={selectedCat === cat.code}
							onclick={() => browseCategory(cat.code)}
						>
							{cat.name}
						</button>
					{/each}
				</div>
				{#if loadingCat}
					<p class="muted">Loading category…</p>
				{:else if catResults.length > 0}
					<div class="cat-results">
						{#each catResults as c}
							<button type="button" class="chip" onclick={() => addCandidate(c)}>
								+ {c.name}
							</button>
						{/each}
					</div>
				{/if}
			{/if}

			{#if items.length > 0}
				<ul class="item-list">
					{#each items as item (item.id)}
						<li class="item-row">
							<div class="item-main">
								<strong>{item.name}</strong>
								{#if ultimateParentFromChain(item.chain)}
									<span class="muted">Made by {ultimateParentFromChain(item.chain)}</span>
								{/if}
							</div>
							<div class="item-controls">
								<select
									aria-label={`Usage for ${item.name}`}
									value={item.usage}
									onchange={(e) => setItemUsage(item.id, (e.target as HTMLSelectElement).value as Usage)}
								>
									{#each usageOptions as u}
										<option value={u.id}>{u.label}</option>
									{/each}
								</select>
								<button type="button" class="btn-link" onclick={() => removeItem(item.id)}>Remove</button>
							</div>
						</li>
					{/each}
				</ul>
			{/if}

			<div class="step-actions sticky-footer">
				<button type="button" class="btn" onclick={goBack}>← Back</button>
				<button
					type="button"
					class="btn primary"
					disabled={items.length === 0}
					onclick={() => goStep(nextStepOf('stuff'), 0, true)}
				>
					Continue ({items.length}) →
				</button>
			</div>
		</section>
	{:else if step === 'values'}
		<section class="panel" data-testid="quiz-values">
			<p class="eyebrow">Values · {valuesAnsweredCount} of {activeValuesIssues.length} answered</p>

			{#each (isMobile ? activeValuesIssues.slice(qIndex, qIndex + 1) : activeValuesIssues) as issue (issue.issue_code)}
				<article class="q-card" data-testid="quiz-case">
					<p class="q-kicker">{issue.label.toUpperCase()}</p>
					<blockquote class="case-box">
						<p class="case-headline">{issue.case.headline}</p>
						<footer class="case-meta">
							<span>{issue.case.status_label}</span>
							<span>·</span>
							<a href={issue.case.source_url} target="_blank" rel="noopener noreferrer">Source ↗</a>
						</footer>
					</blockquote>
					<p class="q-plain">{issue.plain}</p>
					<p class="q-prompt">How much does this kind of thing bother you?</p>
					<div class="answer-row three">
						{#each valueChoices as [val, label]}
							<button
								type="button"
								class="ans-btn"
								class:selected={valuesAnswers[issue.issue_code] === val}
								data-testid="quiz-issue-answer"
								onclick={() => answerIssue(issue.issue_code, val)}
							>
								{label}
							</button>
						{/each}
					</div>
				</article>
			{/each}

			<div class="step-actions sticky-footer">
				<button type="button" class="btn" onclick={goBack}>← Back</button>
				{#if isMobile}
					<span class="muted">{qIndex + 1} / {activeValuesIssues.length}</span>
					<button
						type="button"
						class="btn primary"
						disabled={valuesAnswers[activeValuesIssues[qIndex]?.issue_code] === undefined}
						onclick={() => {
							if (qIndex + 1 < activeValuesIssues.length) goStep('values', qIndex + 1, true);
							else goStep(nextStepOf('values'), 0, true);
						}}
					>
						Next →
					</button>
				{:else}
					<button
						type="button"
						class="btn primary"
						disabled={!allValuesAnswered}
						onclick={() => goStep(nextStepOf('values'), 0, true)}
					>
						Continue →
					</button>
				{/if}
			</div>
		</section>
	{:else if step === 'top3'}
		<section class="panel" data-testid="quiz-top3">
			<p class="eyebrow">Values · Priorities</p>
			<h2>Which of these matter most to you?</h2>
			<p class="lede">
				You said {aLotIssues.length} issues bother you a lot. Pick up to three that matter most, or skip
				if they all matter equally.
			</p>

			<div class="top3-list">
				{#each aLotIssues as issue (issue.issue_code)}
					{@const checked = valuesTop.includes(issue.issue_code)}
					<button
						type="button"
						class="top3-btn"
						class:selected={checked}
						disabled={!checked && valuesTop.length >= 3}
						onclick={() => toggleTop3(issue.issue_code)}
					>
						<strong>{issue.label}</strong>
						<span>{checked ? 'Selected' : 'Pick'}</span>
					</button>
				{/each}
			</div>

			<div class="step-actions sticky-footer">
				<button type="button" class="btn" onclick={goBack}>← Back</button>
				<button
					type="button"
					class="btn"
					onclick={() => {
						valuesTop = [];
						goStep(nextStepOf('top3'), 0, true);
					}}
				>
					They all matter equally
				</button>
				<button
					type="button"
					class="btn primary"
					disabled={valuesTop.length === 0}
					onclick={() => goStep(nextStepOf('top3'), 0, true)}
				>
					Continue ({valuesTop.length}/3) →
				</button>
			</div>
		</section>
	{:else if step === 'politics'}
		<section class="panel" data-testid="quiz-politics">
			<p class="eyebrow">Votes · {politicsAnsweredCount} of {activePoliticsBills.length} answered</p>
			<p class="lede">
				These are real votes in Congress. We'll compare your answers with how lawmakers funded by your
				companies voted.
			</p>

			{#each (isMobile ? activePoliticsBills.slice(qIndex, qIndex + 1) : activePoliticsBills) as bill (bill.id)}
				<article class="q-card" data-testid="quiz-bill">
					<span class="topic-chip">{bill.topic}</span>
					<h3>{bill.title}</h3>
					<p class="q-plain">{bill.plain}</p>
					<p class="q-prompt">How would you have voted?</p>
					<div class="answer-row three">
						{#each billChoices as [val, label]}
							<button
								type="button"
								class="ans-btn"
								class:selected={politicsAnswers[bill.id] === val}
								data-testid="quiz-bill-answer"
								onclick={() => answerBill(bill.id, val)}
							>
								{label}
							</button>
						{/each}
					</div>
				</article>
			{/each}

			<div class="step-actions sticky-footer">
				<button type="button" class="btn" onclick={goBack}>← Back</button>
				{#if isMobile}
					<span class="muted">{qIndex + 1} / {activePoliticsBills.length}</span>
					<button
						type="button"
						class="btn primary"
						disabled={politicsAnswers[activePoliticsBills[qIndex]?.id] === undefined}
						onclick={() => {
							if (qIndex + 1 < activePoliticsBills.length) goStep('politics', qIndex + 1, true);
							else goStep(nextStepOf('politics'), 0, true);
						}}
					>
						Next →
					</button>
				{:else}
					<button
						type="button"
						class="btn primary"
						disabled={!allPoliticsAnswered}
						onclick={() => goStep(nextStepOf('politics'), 0, true)}
					>
						Review answers →
					</button>
				{/if}
			</div>
		</section>
	{:else if step === 'check'}
		<section class="panel" data-testid="quiz-check">
			<p class="eyebrow">Check before building</p>
			<h2>Review your stuff and answers</h2>

			{#if editMode && unansweredNewCount > 0}
				<p class="notice">
					{unansweredNewCount} new question{unansweredNewCount === 1 ? '' : 's'} available since your
					last save.
					{#if (mode === 'values' || mode === 'both') && !allValuesAnswered}
						<button type="button" class="btn-link" onclick={() => goStep('values', 0, true)}>
							Answer values
						</button>
					{/if}
					{#if (mode === 'politics' || mode === 'both') && !allPoliticsAnswered}
						<button type="button" class="btn-link" onclick={() => goStep('politics', 0, true)}>
							Answer votes
						</button>
					{/if}
				</p>
			{/if}

			<h3>Matched products ({matchedItems.length})</h3>
			<ul class="check-list">
				{#each matchedItems as item (item.id)}
					<li>
						<div>
							<strong>{item.name}</strong>
							{#if ultimateParentFromChain(item.chain)}
								<span class="muted"> · Made by {ultimateParentFromChain(item.chain)}</span>
							{/if}
							<span class="muted"> ({item.usage})</span>
						</div>
						<button
							type="button"
							class="btn-link"
							onclick={() => {
								changingItemId = changingItemId === item.id ? null : item.id;
								changeQuery = '';
								changeResults = [];
							}}
						>
							Change
						</button>
						{#if changingItemId === item.id}
							<div class="inline-change">
								<input
									type="search"
									placeholder="Search replacement…"
									value={changeQuery}
									oninput={(e) => searchForChange((e.target as HTMLInputElement).value)}
								/>
								{#each changeResults as c}
									<button type="button" class="cand-btn" onclick={() => pickItemCandidate(item.id, c)}>
										{c.name}
									</button>
								{/each}
							</div>
						{/if}
					</li>
				{/each}
			</ul>

			{#if ambiguousItems.length > 0}
				<h3>Needs picking ({ambiguousItems.length})</h3>
				<ul class="check-list">
					{#each ambiguousItems as item (item.id)}
						<li>
							<strong>{item.raw_input}</strong>
							<div class="cat-results">
								{#each item.candidates ?? [] as c}
									<button type="button" class="chip" onclick={() => pickItemCandidate(item.id, c)}>
										{c.name}
									</button>
								{/each}
							</div>
						</li>
					{/each}
				</ul>
			{/if}

			{#if unmatchedItems.length > 0}
				<h3>Not found ({unmatchedItems.length})</h3>
				<ul class="check-list">
					{#each unmatchedItems as item (item.id)}
						<li>
							<span>{item.raw_input}</span>
							<button type="button" class="btn-link" onclick={() => removeItem(item.id)}>Remove</button>
						</li>
					{/each}
				</ul>
			{/if}

			<h3>Your answers</h3>
			{#if mode === 'values' || mode === 'both'}
				<ul class="check-list">
					{#each activeValuesIssues as issue, idx}
						{@const ans = valuesAnswers[issue.issue_code]}
						<li>
							<span>
								<strong>{issue.label}:</strong>
								{ans === 2 ? 'A lot' : ans === 1 ? 'Somewhat' : ans === 0 ? 'Not much' : 'Unanswered'}
								{#if valuesTop.includes(issue.issue_code)} (Top 3){/if}
							</span>
							<button type="button" class="btn-link" onclick={() => goStep('values', idx, true)}>Edit</button>
						</li>
					{/each}
				</ul>
			{/if}
			{#if mode === 'politics' || mode === 'both'}
				<ul class="check-list">
					{#each activePoliticsBills as bill, idx}
						{@const v = politicsAnswers[bill.id]}
						<li>
							<span>
								<strong>{bill.title}:</strong>
								{v === 'yea' ? 'Yes' : v === 'nay' ? 'No' : v === 'unsure' ? 'Not sure' : 'Unanswered'}
							</span>
							<button type="button" class="btn-link" onclick={() => goStep('politics', idx, true)}>Edit</button>
						</li>
					{/each}
				</ul>
			{/if}

			{#if submitError}
				<p class="error">{submitError}</p>
			{/if}

			<div class="step-actions sticky-footer">
				<button type="button" class="btn" onclick={goBack}>← Back</button>
				<button
					type="button"
					class="btn primary"
					disabled={submitting || items.length === 0 || ((mode === 'values' || mode === 'both') && !allValuesAnswered)}
					onclick={submitQuiz}
				>
					{submitting ? 'Building report…' : editMode ? 'Save changes' : 'Build my report'}
				</button>
			</div>
		</section>
	{:else if step === 'done'}
		<section class="panel" data-testid="quiz-done">
			<p class="eyebrow">Report ready</p>
			<h2>Your report is ready</h2>
			<p class="lede">
				{#if savedOnDevice}
					Saved to this device so you can edit or delete it later.
				{:else}
					Copy your edit link below if you want to change your answers later.
				{/if}
			</p>
			<div class="step-actions">
				<a class="btn primary" href={`/r/${createdProfileId}`}>Open my report →</a>
				{#if shareURL}
					<button type="button" class="btn" onclick={() => copyText(shareURL, 'share')}>
						{copiedShare ? 'Copied share link' : 'Copy share link'}
					</button>
				{/if}
				{#if editURL}
					<button type="button" class="btn" onclick={() => copyText(editURL, 'edit')}>
						{copiedEdit ? 'Copied edit link' : 'Copy edit link'}
					</button>
				{/if}
			</div>
		</section>
	{/if}
</div>

<style>
	.quiz-shell {
		max-width: 760px;
		margin: 0 auto;
		padding: 1.5rem 1rem 5rem;
	}
	.progress-bar {
		display: flex;
		gap: 0.4rem;
		margin-bottom: 1.25rem;
		flex-wrap: wrap;
	}
	.prog-seg {
		flex: 1;
		min-width: 72px;
		display: flex;
		align-items: center;
		gap: 0.4rem;
		padding: 0.45rem 0.65rem;
		border: 1px solid var(--border, #c8c1b2);
		background: var(--surface, #faf7f0);
		cursor: pointer;
		font-size: 0.85rem;
	}
	.prog-seg.active {
		border-color: var(--olive, #556b2f);
		background: var(--olive-tint, #eef3e4);
		font-weight: 600;
	}
	.prog-seg.done {
		opacity: 0.85;
	}
	.panel {
		background: var(--surface, #faf7f0);
		border: 1px solid var(--border, #c8c1b2);
		padding: 1.5rem;
	}
	.eyebrow {
		text-transform: uppercase;
		letter-spacing: 0.08em;
		font-size: 0.78rem;
		color: var(--muted, #5c564c);
		margin: 0 0 0.5rem;
	}
	.lede {
		color: var(--muted, #4f4a40);
		margin: 0.5rem 0 1.25rem;
	}
	.notice {
		padding: 0.75rem 1rem;
		background: var(--olive-tint, #eef3e4);
		border-left: 3px solid var(--olive, #556b2f);
		margin: 1rem 0;
	}
	.error {
		color: #9e2a2b;
		font-weight: 600;
	}
	.choice-group {
		border: 0;
		padding: 0;
		margin: 1.25rem 0;
	}
	.choice-group legend {
		font-weight: 600;
		margin-bottom: 0.6rem;
	}
	.choice-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
		gap: 0.65rem;
	}
	.choice-card {
		text-align: left;
		padding: 0.85rem;
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
		cursor: pointer;
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
	}
	.choice-card.selected {
		border-color: var(--olive, #556b2f);
		background: var(--olive-tint, #eef3e4);
	}
	.choice-card:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}
	.cap {
		text-transform: capitalize;
	}
	.search-row {
		display: flex;
		gap: 0.5rem;
		margin-bottom: 0.75rem;
	}
	.search-row input {
		flex: 1;
		padding: 0.6rem 0.75rem;
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
	}
	.cand-list,
	.item-list,
	.check-list {
		list-style: none;
		padding: 0;
		margin: 0.75rem 0 1rem;
	}
	.cand-btn {
		width: 100%;
		text-align: left;
		padding: 0.55rem 0.75rem;
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
		margin-bottom: 0.35rem;
		cursor: pointer;
		display: flex;
		justify-content: space-between;
		gap: 0.5rem;
	}
	.cand-chain,
	.muted {
		color: var(--muted, #5c564c);
		font-size: 0.88rem;
	}
	.cat-bar,
	.cat-results {
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
		align-items: center;
		margin: 0.6rem 0;
	}
	.chip {
		padding: 0.35rem 0.7rem;
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
		cursor: pointer;
		font-size: 0.85rem;
	}
	.chip.selected {
		border-color: var(--olive, #556b2f);
		background: var(--olive-tint, #eef3e4);
	}
	.item-row,
	.check-list li {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 0.75rem;
		padding: 0.6rem 0;
		border-bottom: 1px solid var(--border, #e0d9c8);
		flex-wrap: wrap;
	}
	.item-main {
		display: flex;
		flex-direction: column;
	}
	.item-controls {
		display: flex;
		gap: 0.5rem;
		align-items: center;
	}
	.q-card {
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
		padding: 1.15rem;
		margin-bottom: 1rem;
	}
	.q-kicker {
		font-size: 0.78rem;
		letter-spacing: 0.08em;
		font-weight: 700;
		margin: 0 0 0.5rem;
		color: var(--olive, #556b2f);
	}
	.case-box {
		margin: 0 0 0.85rem;
		padding: 0.75rem 0.9rem;
		background: var(--surface, #faf7f0);
		border-left: 3px solid var(--border, #b5ab98);
	}
	.case-headline {
		margin: 0 0 0.35rem;
	}
	.case-meta {
		display: flex;
		gap: 0.4rem;
		font-size: 0.84rem;
		color: var(--muted, #5c564c);
	}
	.topic-chip {
		display: inline-block;
		font-size: 0.76rem;
		text-transform: uppercase;
		letter-spacing: 0.06em;
		padding: 0.2rem 0.5rem;
		background: var(--surface, #faf7f0);
		border: 1px solid var(--border, #c8c1b2);
		margin-bottom: 0.4rem;
	}
	.q-plain {
		margin: 0.4rem 0 0.75rem;
	}
	.q-prompt {
		font-weight: 600;
		margin: 0 0 0.5rem;
	}
	.answer-row.three {
		display: grid;
		grid-template-columns: repeat(3, 1fr);
		gap: 0.5rem;
	}
	.ans-btn {
		padding: 0.65rem 0.5rem;
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
		cursor: pointer;
		font-weight: 500;
	}
	.ans-btn.selected {
		border-color: var(--olive, #556b2f);
		background: var(--olive-tint, #eef3e4);
		font-weight: 700;
	}
	.top3-list {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
		margin: 1rem 0;
	}
	.top3-btn {
		display: flex;
		justify-content: space-between;
		padding: 0.75rem 1rem;
		border: 1px solid var(--border, #c8c1b2);
		background: #fff;
		cursor: pointer;
	}
	.top3-btn.selected {
		border-color: var(--olive, #556b2f);
		background: var(--olive-tint, #eef3e4);
	}
	.step-actions {
		display: flex;
		gap: 0.75rem;
		align-items: center;
		justify-content: space-between;
		margin-top: 1.25rem;
		flex-wrap: wrap;
	}
	.btn {
		padding: 0.65rem 1.1rem;
		border: 1px solid var(--border, #8c8374);
		background: #fff;
		cursor: pointer;
		text-decoration: none;
		color: inherit;
		font-weight: 600;
	}
	.btn.primary {
		background: var(--olive, #556b2f);
		border-color: var(--olive, #556b2f);
		color: #fff;
	}
	.btn:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}
	.btn-link {
		background: none;
		border: 0;
		color: var(--olive, #556b2f);
		cursor: pointer;
		text-decoration: underline;
		padding: 0;
	}
	.inline-change {
		width: 100%;
		margin-top: 0.5rem;
	}
	@media (max-width: 720px) {
		.answer-row.three {
			grid-template-columns: 1fr;
		}
		.sticky-footer {
			position: fixed;
			left: 0;
			right: 0;
			bottom: 0;
			background: var(--surface, #faf7f0);
			border-top: 1px solid var(--border, #c8c1b2);
			padding: 0.75rem 1rem;
			margin: 0;
			z-index: 20;
		}
	}
</style>
