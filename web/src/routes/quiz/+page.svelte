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
	import { humanizeIssue } from '$lib/format';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	type Mode = 'values' | 'politics' | 'both';
	type Length = 'short' | 'medium' | 'long';
	type Usage = 'daily' | 'weekly' | 'monthly' | 'rarely';
	type Step = 'start' | 'stuff' | 'values' | 'top3' | 'politics' | 'check' | 'done';
	type BillVote = 'yea' | 'nay' | 'skip';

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

	const valuesAvailable = $derived(
		Boolean(data.quiz.values?.available) && (data.quiz.values?.issues?.length ?? 0) > 0
	);
	const politicsAvailable = $derived(
		Boolean(data.quiz.politics?.available) && (data.quiz.politics?.bills?.length ?? 0) > 0
	);
	const allValuesIssues = $derived(data.quiz.values?.issues ?? []);
	const allPoliticsBills = $derived(data.quiz.politics?.bills ?? []);
	const quizSeed = $derived(data.quiz.seed ?? 1);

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
	let legacyEditNotice = $state(false);
	let loadingEdit = $state(false);

	// Step 3 (Your stuff) search & category state
	let searchQuery = $state('');
	let searchResults = $state<Candidate[]>([]);
	let searching = $state(false);
	let selectedCat = $state<string>('');
	let catResults = $state<Candidate[]>([]);
	let loadingCat = $state(false);
	let searchTimer: ReturnType<typeof setTimeout> | null = null;

	// Step 4 (Check) inline entity changer
	let changingItemId = $state<string | null>(null);
	let changeQuery = $state('');
	let changeResults = $state<Candidate[]>([]);
	let submitting = $state(false);
	let submitError = $state('');

	let itemSeq = 0;
	function makeItemId(): string {
		if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
			return crypto.randomUUID();
		}
		itemSeq += 1;
		return `item-${Date.now()}-${itemSeq}-${Math.random().toString(36).slice(2, 8)}`;
	}

	// Step 5 (Done) state
	let createdProfileId = $state('');
	let createdEditToken = $state('');
	let savedOnDevice = $state(true);
	let copiedShare = $state(false);
	let copiedEdit = $state(false);

	const valueChoices: [number, string][] = [
		[0, 'Not much'],
		[1, 'Somewhat'],
		[2, 'A lot']
	];

	const politicsChoices: [BillVote, string][] = [
		['yea', 'Yes'],
		['nay', 'No'],
		['skip', 'Not sure']
	];

	const usageOptions: { id: Usage; label: string }[] = [
		{ id: 'daily', label: 'Daily' },
		{ id: 'weekly', label: 'Weekly' },
		{ id: 'monthly', label: 'Monthly' },
		{ id: 'rarely', label: 'Rarely' }
	];

	// Only top-level categories that actually have entities behind them. Most of the
	// taxonomy (apparel, retail, tech, ...) has nothing tagged to it yet, and offering
	// an empty category is a dead end.
	const topCategories = $derived(
		data.categories.filter((c) => !c.parent_code && (c.entity_count ?? 0) > 0).slice(0, 8)
	);

	// Filtered lists for current length
	const activeValuesQuestions = $derived.by(() => {
		const counts = data.quiz.values?.counts ?? { short: 5, medium: 8, long: 12 };
		const cap = counts[length] ?? allValuesIssues.length;
		return allValuesIssues.slice(0, cap);
	});
	const activePoliticsStatements = $derived(
		allPoliticsBills.filter((b) => b.lists.includes(length))
	);

	const valuesAnsweredCount = $derived(
		activeValuesQuestions.filter((q) => valuesAnswers[q.issue_code] !== undefined).length
	);
	const valuesComplete = $derived(
		activeValuesQuestions.length > 0 && valuesAnsweredCount === activeValuesQuestions.length
	);
	const aLotIssues = $derived(
		activeValuesQuestions.filter((q) => valuesAnswers[q.issue_code] === 2)
	);
	const needsTop3 = $derived(
		(mode === 'values' || mode === 'both') && aLotIssues.length > 3
	);

	const politicsAnsweredCount = $derived(
		activePoliticsStatements.filter((s) => politicsAnswers[s.id] !== undefined).length
	);
	const politicsSkippedCount = $derived(
		activePoliticsStatements.filter((s) => politicsAnswers[s.id] === 'skip').length
	);
	const politicsComplete = $derived(
		activePoliticsStatements.length > 0 && politicsAnsweredCount === activePoliticsStatements.length
	);

	// Step list dynamically reflects only included steps for the chosen mode (spec v7 §2.1: stuff first).
	const visibleSteps = $derived.by(() => {
		const out: { id: Step; label: string }[] = [{ id: 'stuff', label: 'Your stuff' }];
		if (mode === 'values' || mode === 'both') {
			out.push({ id: 'values', label: 'Values' });
			if (needsTop3) out.push({ id: 'top3', label: 'Top 3' });
		}
		if (mode === 'politics' || mode === 'both') out.push({ id: 'politics', label: 'Politics' });
		out.push({ id: 'check', label: 'Check' });
		out.push({ id: 'done', label: 'Report' });
		return out;
	});

	const currentStepIndex = $derived(visibleSteps.findIndex((s) => s.id === step));

	const availableModes = $derived.by(() => {
		const defs: { id: Mode; label: string; desc: string }[] = [];
		if (valuesAvailable) {
			defs.push({
				id: 'values',
				label: 'Values',
				desc: 'How companies treat workers, customers, the planet and the law.'
			});
		}
		if (politicsAvailable) {
			defs.push({
				id: 'politics',
				label: 'Politics',
				desc: 'Real bills Congress voted on, matched to how companies’ PAC money lines up.'
			});
		}
		if (valuesAvailable && politicsAvailable) {
			defs.push({
				id: 'both',
				label: 'Values and politics',
				desc: 'The full picture, side by side in one report.'
			});
		}
		return defs;
	});

	const lengthCards = $derived.by(() => {
		const vCounts = data.quiz.values?.counts ?? { short: 5, medium: 8, long: 10 };
		const pCounts = data.quiz.politics?.counts ?? { short: 6, medium: 12, long: 20 };
		const lens: { id: Length; label: string }[] = [
			{ id: 'short', label: 'Short' },
			{ id: 'medium', label: 'Medium' },
			{ id: 'long', label: 'Long' }
		];
		return lens.map((l) => {
			const v = vCounts[l.id] ?? 0;
			const p = pCounts[l.id] ?? 0;
			const n = mode === 'values' ? v : mode === 'politics' ? p : v + p;
			const mins = Math.max(2, Math.round(n / 5) + 2);
			return { ...l, count: `${n} questions`, time: `About ${mins} min` };
		});
	});

	function issueGroupLabel(issueCode: string): string {
		const prefix = issueCode.split('.')[0];
		switch (prefix) {
			case 'labor':
				return 'Labor';
			case 'env':
				return 'Environment';
			case 'consumer':
				return 'Consumers';
			case 'gov':
				return 'Business ethics';
			case 'rights':
				return 'Human rights';
			default:
				return 'Values';
		}
	}

	function axisLabel(axis: string): string {
		return axis === 'economy' ? 'Economy' : 'Personal choices';
	}

	function lengthTitle(l: Length): string {
		return l.charAt(0).toUpperCase() + l.slice(1);
	}

	function persistDraft() {
		if (!browser || !draftReady || editMode || step === 'done') return;
		try {
			window.sessionStorage.setItem(
				DRAFT_KEY,
				JSON.stringify({ mode, length, step, qIndex, valuesAnswers, valuesTop, politicsAnswers, items })
			);
		} catch {
			// ignore storage errors
		}
	}

	function clearDraft() {
		if (!browser) return;
		try {
			window.sessionStorage.removeItem(DRAFT_KEY);
		} catch {
			// ignore
		}
	}

	$effect(() => {
		// Keep sessionStorage draft in sync on every state change.
		void mode;
		void length;
		void step;
		void qIndex;
		void valuesAnswers;
		void valuesTop;
		void politicsAnswers;
		void items;
		persistDraft();
	});

	function parseQuestionParam(raw: string | null, maxLen: number): number | null {
		if (!raw || !/^\d+$/.test(raw.trim())) return null;
		const n = Number(raw.trim());
		if (!Number.isInteger(n) || n < 1 || n > maxLen) return null;
		return n - 1;
	}

	function syncQuestionHistory(targetStep: Step, targetQ: number, replace = false) {
		if (!browser || !isMobile) return;
		try {
			const u = new URL(window.location.href);
			if (targetStep === 'values' || targetStep === 'politics') {
				u.searchParams.set('step', targetStep);
				u.searchParams.set('q', String(targetQ + 1));
			} else {
				u.searchParams.delete('step');
				u.searchParams.delete('q');
			}
			const state = { quizStep: targetStep, quizQ: targetQ };
			if (replace) {
				replaceState(u, state);
			} else {
				pushState(u, state);
			}
		} catch {
			// ignore history errors in restricted frames
		}
	}

	function applyQuestionUrl(url: URL, savedStep: Step | null, savedQ: number) {
		const stepParam = url.searchParams.get('step');
		const qParam = url.searchParams.get('q');

		if (stepParam === 'values') {
			if (mode === 'politics') mode = 'both';
			step = 'values';
			const idx = parseQuestionParam(qParam, activeValuesQuestions.length);
			qIndex = idx !== null ? idx : 0;
			return;
		}
		if (stepParam === 'politics' && politicsAvailable) {
			if (mode === 'values') mode = 'both';
			step = 'politics';
			const idx = parseQuestionParam(qParam, activePoliticsStatements.length);
			qIndex = idx !== null ? idx : 0;
			return;
		}
		if (qParam !== null) {
			if (savedStep === 'values') {
				step = 'values';
				const idx = parseQuestionParam(qParam, activeValuesQuestions.length);
				qIndex = idx !== null ? idx : Math.min(savedQ, Math.max(0, activeValuesQuestions.length - 1));
			} else if (savedStep === 'politics' && politicsAvailable) {
				step = 'politics';
				const idx = parseQuestionParam(qParam, activePoliticsStatements.length);
				qIndex =
					idx !== null ? idx : Math.min(savedQ, Math.max(0, activePoliticsStatements.length - 1));
			} else {
				step = 'start';
				qIndex = 0;
			}
			return;
		}
		if (savedStep) {
			step = savedStep;
			const maxLen =
				savedStep === 'values'
					? activeValuesQuestions.length
					: savedStep === 'politics'
						? activePoliticsStatements.length
						: 0;
			qIndex = maxLen > 0 ? Math.max(0, Math.min(savedQ, maxLen - 1)) : 0;
		}
	}

	onMount(() => {
		const mql = window.matchMedia('(max-width: 899px)');
		isMobile = mql.matches;
		const onMql = (e: MediaQueryListEvent) => {
			isMobile = e.matches;
		};
		mql.addEventListener('change', onMql);

		const onPopState = (e: PopStateEvent) => {
			const rawState = e.state as Record<string, unknown> | null;
			const st = (rawState?.['sveltekit:states'] ?? rawState) as {
				quizStep?: Step;
				quizQ?: number;
			} | null;
			if (st?.quizStep) {
				step = st.quizStep;
				const maxLen =
					st.quizStep === 'values'
						? activeValuesQuestions.length
						: st.quizStep === 'politics'
							? activePoliticsStatements.length
							: 0;
				qIndex = maxLen > 0 ? Math.max(0, Math.min(st.quizQ ?? 0, maxLen - 1)) : 0;
				return;
			}
			const u = new URL(window.location.href);
			const sp = u.searchParams.get('step');
			const qp = u.searchParams.get('q');
			if (sp === 'values') {
				step = 'values';
				const idx = parseQuestionParam(qp, activeValuesQuestions.length);
				qIndex = idx ?? 0;
			} else if (sp === 'politics' && politicsAvailable) {
				step = 'politics';
				const idx = parseQuestionParam(qp, activePoliticsStatements.length);
				qIndex = idx ?? 0;
			} else if (!sp && !qp) {
				step = 'start';
				qIndex = 0;
			}
		};
		window.addEventListener('popstate', onPopState);

		void initQuiz();

		return () => {
			mql.removeEventListener('change', onMql);
			window.removeEventListener('popstate', onPopState);
		};
	});

	async function initQuiz() {
		// Set default mode based on what is available.
		if (valuesAvailable && politicsAvailable) {
			mode = 'both';
		} else if (valuesAvailable) {
			mode = 'values';
		} else if (politicsAvailable) {
			mode = 'politics';
		}

		// Handle ?edit={id}
		if (data.editId) {
			editId = data.editId;
			const tok = getEditToken(data.editId);
			if (!tok) {
				editLoadError =
					'This device does not have the private edit link for that report. Open the private edit link you saved, or start a new quiz.';
				return;
			}
			editToken = tok;
			editMode = true;
			loadingEdit = true;
			try {
				const api = createBrowserApi();
				const res = await api.GET('/v1/profiles/{id}', {
					params: {
						path: { id: data.editId },
						header: { 'X-Edit-Token': tok }
					}
				});
				if (res.error || !res.data?.profile) {
					editLoadError =
						res.response?.status === 403
							? 'That edit token was not accepted for this report.'
							: 'Could not load your saved answers.';
					editMode = false;
					return;
				}
				const prof = res.data.profile;
				const qv = prof.quiz_version ?? 3;
				if (prof.mode === 'values' || prof.mode === 'politics' || prof.mode === 'both') {
					if (prof.mode === 'values' && !valuesAvailable && politicsAvailable) mode = 'politics';
					else if (prof.mode === 'politics' && !politicsAvailable && valuesAvailable) mode = 'values';
					else if (prof.mode === 'both' && !valuesAvailable && politicsAvailable) mode = 'politics';
					else if (prof.mode === 'both' && !politicsAvailable && valuesAvailable) mode = 'values';
					else mode = prof.mode;
				}
				if (prof.length === 'short' || prof.length === 'medium' || prof.length === 'long') {
					length = prof.length;
				}
				if (qv < 4) {
					// Legacy v3 profile: keep products, clear answers, show notice (§5.1).
					legacyEditNotice = true;
					valuesAnswers = {};
					valuesTop = [];
					politicsAnswers = {};
				} else {
					if (prof.values_answers) {
						valuesAnswers = { ...prof.values_answers };
					}
					if (Array.isArray(prof.values_top)) {
						valuesTop = [...prof.values_top];
					}
					if (prof.politics_answers) {
						const mappedPol: Record<string, BillVote> = {};
						for (const [k, v] of Object.entries(prof.politics_answers)) {
							if (v === 'yea' || v === 'nay' || v === 'skip') mappedPol[k] = v;
						}
						politicsAnswers = mappedPol;
					}
				}
				const loadedItems: DraftItem[] = [];
				for (const it of prof.items ?? []) {
					const raw = it.raw_input || '';
					if (!raw) continue;
					let chain = '';
					let name = raw;
					if (it.entity_id) {
						const [entRes, linRes] = await Promise.all([
							api.GET('/v1/entities/{id}', { params: { path: { id: it.entity_id } } }),
							api.GET('/v1/entities/{id}/lineage', { params: { path: { id: it.entity_id } } })
						]);
						if (entRes.data?.entity?.name) name = entRes.data.entity.name;
						const linSteps = linRes.data?.lineage ?? [];
						if (linSteps.length > 0) {
							chain = linSteps.map((s) => s.name).join(' → ');
						}
					}
					loadedItems.push({
						id: makeItemId(),
						raw_input: raw,
						entity_id: it.entity_id ?? null,
						name,
						chain,
						usage: (it.usage as Usage) || 'weekly'
					});
				}
				items = loadedItems;
				step = qv < 4 ? (mode === 'politics' ? 'politics' : 'values') : 'check';
			} catch {
				editLoadError = 'Network error while loading your saved answers.';
				editMode = false;
			} finally {
				loadingEdit = false;
			}
			return;
		}

		// Restore unfinished draft from sessionStorage (reload preserves answers).
		let savedStep: Step | null = null;
		let savedQ = 0;
		try {
			const raw = window.sessionStorage.getItem(DRAFT_KEY);
			if (raw) {
				const saved = JSON.parse(raw);
				if (saved.mode === 'values' && valuesAvailable) mode = 'values';
				else if (saved.mode === 'politics' && politicsAvailable) mode = 'politics';
				else if (saved.mode === 'both' && valuesAvailable && politicsAvailable) mode = 'both';
				if (saved.length === 'short' || saved.length === 'medium' || saved.length === 'long') {
					length = saved.length;
				}
				if (saved.valuesAnswers && typeof saved.valuesAnswers === 'object') {
					valuesAnswers = saved.valuesAnswers;
				}
				if (Array.isArray(saved.valuesTop)) {
					valuesTop = saved.valuesTop;
				}
				if (saved.politicsAnswers && typeof saved.politicsAnswers === 'object') {
					politicsAnswers = saved.politicsAnswers;
				}
				if (Array.isArray(saved.items)) {
					items = saved.items;
				}
				if (
					saved.step &&
					['start', 'stuff', 'values', 'top3', 'politics', 'check'].includes(saved.step)
				) {
					savedStep = saved.step;
				}
				if (typeof saved.qIndex === 'number' && Number.isInteger(saved.qIndex) && saved.qIndex >= 0) {
					savedQ = saved.qIndex;
				}
			}
		} catch {
			// ignore invalid draft
		}

		// Wait one tick so derived activeValuesQuestions/activePoliticsStatements reflect restored length.
		await tick();
		applyQuestionUrl(new URL(window.location.href), savedStep, savedQ);

		// Preload first category suggestions if categories exist
		if (topCategories.length > 0) {
			selectCategory(topCategories[0].code);
		}
		draftReady = true;
	}

	function startQuiz() {
		step = 'stuff';
		qIndex = 0;
		syncQuestionHistory('stuff', 0);
		window.scrollTo({ top: 0, behavior: 'smooth' });
	}

	function goStep(target: Step, targetQ = 0) {
		step = target;
		qIndex = targetQ;
		syncQuestionHistory(target, targetQ);
		if (browser) window.scrollTo({ top: 0, behavior: 'smooth' });
	}

	function mobileBackFromValues() {
		if (qIndex > 0) {
			qIndex -= 1;
			syncQuestionHistory('values', qIndex);
			if (browser) window.scrollTo({ top: 0, behavior: 'smooth' });
			return;
		}
		goStep(editMode ? 'check' : 'stuff', 0);
	}

	function mobileNextFromValues() {
		const q = activeValuesQuestions[qIndex];
		if (!q || valuesAnswers[q.issue_code] === undefined) return;
		if (qIndex < activeValuesQuestions.length - 1) {
			qIndex += 1;
			syncQuestionHistory('values', qIndex);
			if (browser) window.scrollTo({ top: 0, behavior: 'smooth' });
			return;
		}
		if (!valuesComplete) {
			const missing = activeValuesQuestions.findIndex(
				(item) => valuesAnswers[item.issue_code] === undefined
			);
			if (missing >= 0) {
				qIndex = missing;
				syncQuestionHistory('values', qIndex);
				return;
			}
		}
		goNextFromValues();
	}

	function mobileBackFromPolitics() {
		if (qIndex > 0) {
			qIndex -= 1;
			syncQuestionHistory('politics', qIndex);
			if (browser) window.scrollTo({ top: 0, behavior: 'smooth' });
			return;
		}
		if (editMode) {
			goStep('check', 0);
		} else if (mode === 'both') {
			if (needsTop3) goStep('top3', 0);
			else goStep('values', Math.max(0, activeValuesQuestions.length - 1));
		} else {
			goStep('stuff', 0);
		}
	}

	function mobileNextFromPolitics() {
		const st = activePoliticsStatements[qIndex];
		if (!st || politicsAnswers[st.id] === undefined) return;
		if (qIndex < activePoliticsStatements.length - 1) {
			qIndex += 1;
			syncQuestionHistory('politics', qIndex);
			if (browser) window.scrollTo({ top: 0, behavior: 'smooth' });
			return;
		}
		if (!politicsComplete) {
			const missing = activePoliticsStatements.findIndex(
				(item) => politicsAnswers[item.id] === undefined
			);
			if (missing >= 0) {
				qIndex = missing;
				syncQuestionHistory('politics', qIndex);
				return;
			}
		}
		goNextFromPolitics();
	}

	function canJumpToStep(target: Step): boolean {
		if (step === 'done' || target === 'done' || target === step) return false;
		if (editMode) return true;
		const needsValues = mode === 'values' || mode === 'both';
		const needsPolitics = mode === 'politics' || mode === 'both';
		switch (target) {
			case 'stuff':
				return true;
			case 'values':
				return needsValues && items.length > 0;
			case 'top3':
				return needsTop3 && items.length > 0 && valuesComplete;
			case 'politics':
				return needsPolitics && items.length > 0 && (!needsValues || valuesComplete);
			case 'check':
				return (
					items.length > 0 &&
					(!needsValues || valuesComplete) &&
					(!needsPolitics || politicsComplete)
				);
			default:
				return false;
		}
	}

	async function jumpToStep(target: Step) {
		if (!canJumpToStep(target)) return;
		if (target === 'check') {
			await resolveUnmatchedItems();
		}
		goStep(target);
	}

	function goNextFromValues() {
		if (!valuesComplete) return;
		if (needsTop3) {
			goStep('top3');
			return;
		}
		if (mode === 'both') {
			goStep('politics');
			return;
		}
		void goToCheck();
	}

	function toggleTopIssue(code: string) {
		if (valuesTop.includes(code)) {
			valuesTop = valuesTop.filter((c) => c !== code);
		} else if (valuesTop.length < 3) {
			valuesTop = [...valuesTop, code];
		}
	}

	function goNextFromTop3() {
		if (mode === 'both') {
			goStep('politics');
			return;
		}
		void goToCheck();
	}

	function goBackFromPolitics() {
		if (mode === 'both') {
			goStep(needsTop3 ? 'top3' : 'values');
		} else {
			goStep('stuff');
		}
	}

	function goNextFromPolitics() {
		if (!politicsComplete) return;
		void goToCheck();
	}

	function goBackFromStuff() {
		goStep(editMode ? 'check' : 'start');
	}

	async function resolveUnmatchedItems() {
		const api = createBrowserApi();
		const updated = await Promise.all(
			items.map(async (it) => {
				if (it.entity_id || (it.candidates && it.candidates.length > 0)) return it;
				const res = await api.GET('/v1/search', {
					params: { query: { q: it.raw_input, limit: 4 } }
				});
				const results = (res.data?.results ?? []).map((r) => ({
					entity_id: r.entity_id,
					name: r.name,
					kind: r.kind,
					match_confidence: r.match_confidence
				}));
				return { ...it, candidates: results };
			})
		);
		items = updated;
	}

	async function goToCheck() {
		await resolveUnmatchedItems();
		goStep('check');
	}

	async function goNextFromStuff() {
		if (mode === 'values' || mode === 'both') {
			goStep('values');
		} else {
			goStep('politics');
		}
	}

	function handleSearchInput() {
		if (searchTimer) clearTimeout(searchTimer);
		const q = searchQuery.trim();
		if (q.length < 2) {
			searchResults = [];
			searching = false;
			return;
		}
		searching = true;
		searchTimer = setTimeout(async () => {
			try {
				const api = createBrowserApi();
				const res = await api.GET('/v1/search', {
					params: { query: { q, limit: 6 } }
				});
				searchResults = (res.data?.results ?? []).map((r) => ({
					entity_id: r.entity_id,
					name: r.name,
					kind: r.kind,
					match_confidence: r.match_confidence
				}));
			} catch {
				searchResults = [];
			} finally {
				searching = false;
			}
		}, 180);
	}

	async function selectCategory(code: string) {
		selectedCat = code;
		loadingCat = true;
		try {
			const api = createBrowserApi();
			// Browse the category's own tags. Searching for the label matched any
			// company with that word in its name ("Retail" -> BT Retail, GS Retail).
			const res = await api.GET('/v1/categories/{code}/entities', {
				params: { path: { code }, query: { limit: 6 } }
			});
			catResults = (res.data?.results ?? []).map((r) => ({
				entity_id: r.entity_id,
				name: r.name,
				kind: r.kind,
				match_confidence: r.match_confidence
			}));
		} catch {
			catResults = [];
		} finally {
			loadingCat = false;
		}
	}

	function isEntityAdded(entityId: string): boolean {
		return items.some((it) => it.entity_id === entityId);
	}

	function toggleCandidate(cand: Candidate) {
		if (isEntityAdded(cand.entity_id)) {
			items = items.filter((it) => it.entity_id !== cand.entity_id);
			return;
		}
		const newId = makeItemId();
		items = [
			...items,
			{
				id: newId,
				raw_input: cand.name,
				entity_id: cand.entity_id,
				name: cand.name,
				chain: cand.chain || (cand.kind === 'company' ? 'Company' : ''),
				usage: 'weekly'
			}
		];
		if (!cand.chain) {
			const api = createBrowserApi();
			api.GET('/v1/entities/{id}/lineage', {
				params: { path: { id: cand.entity_id } }
			})
				.then((lin) => {
					const steps = lin.data?.lineage ?? [];
					const resolvedChain =
						steps.length > 0
							? steps.map((s) => s.name).join(' → ')
							: cand.kind === 'company'
								? 'Company'
								: 'Independent';
					items = items.map((it) => (it.id === newId ? { ...it, chain: resolvedChain } : it));
				})
				.catch(() => {});
		}
	}

	function addFreeTextItem() {
		const raw = searchQuery.trim();
		if (!raw) return;
		if (items.some((it) => it.raw_input.toLowerCase() === raw.toLowerCase())) {
			searchQuery = '';
			searchResults = [];
			return;
		}
		items = [
			...items,
			{
				id: makeItemId(),
				raw_input: raw,
				entity_id: null,
				name: raw,
				chain: '',
				usage: 'weekly'
			}
		];
		searchQuery = '';
		searchResults = [];
	}

	function removeItem(id: string) {
		items = items.filter((it) => it.id !== id);
	}

	function setItemUsage(id: string, usage: Usage) {
		items = items.map((it) => (it.id === id ? { ...it, usage } : it));
	}

	async function pickCandidateForItem(itemId: string, cand: Candidate) {
		let chain = '';
		try {
			const api = createBrowserApi();
			const lin = await api.GET('/v1/entities/{id}/lineage', {
				params: { path: { id: cand.entity_id } }
			});
			const steps = lin.data?.lineage ?? [];
			chain = steps.length > 0 ? steps.map((s) => s.name).join(' → ') : 'Independent';
		} catch {
			chain = '';
		}
		items = items.map((it) =>
			it.id === itemId
				? {
						...it,
						entity_id: cand.entity_id,
						name: cand.name,
						chain,
						candidates: undefined
					}
				: it
		);
		changingItemId = null;
		changeQuery = '';
		changeResults = [];
	}

	async function searchReplacement() {
		const q = changeQuery.trim();
		if (q.length < 2) {
			changeResults = [];
			return;
		}
		const api = createBrowserApi();
		const res = await api.GET('/v1/search', { params: { query: { q, limit: 5 } } });
		changeResults = (res.data?.results ?? []).map((r) => ({
			entity_id: r.entity_id,
			name: r.name,
			kind: r.kind,
			match_confidence: r.match_confidence
		}));
	}

	async function submitQuiz() {
		submitting = true;
		submitError = '';

		// Only submit answers for the active questions in the chosen mode & length.
		const activeValPayload: Record<string, number> = {};
		const activeCasesPayload: Record<string, string> = {};
		if (mode === 'values' || mode === 'both') {
			for (const q of activeValuesQuestions) {
				if (valuesAnswers[q.issue_code] !== undefined) {
					activeValPayload[q.issue_code] = valuesAnswers[q.issue_code];
				}
				if (q.case?.id) {
					activeCasesPayload[q.issue_code] = q.case.id;
				}
			}
		}

		const activePolPayload: Record<string, BillVote> = {};
		if (mode === 'politics' || mode === 'both') {
			for (const s of activePoliticsStatements) {
				if (politicsAnswers[s.id] !== undefined) {
					activePolPayload[s.id] = politicsAnswers[s.id];
				}
			}
		}

		const payloadItems = items.map((it) => ({
			raw_input: it.raw_input,
			entity_id: it.entity_id,
			usage: it.usage
		}));

		const activeTopPayload =
			mode === 'politics'
				? undefined
				: valuesTop.filter((code) => activeValPayload[code] === 2).slice(0, 3);

		try {
			const api = createBrowserApi();
			if (editMode && editId && editToken) {
				const { data: res, error } = await api.PATCH('/v1/profiles/{id}', {
					params: {
						path: { id: editId },
						header: { 'X-Edit-Token': editToken }
					},
					body: {
						quiz_version: 4,
						quiz_seed: quizSeed,
						mode,
						length,
						values_answers: mode === 'politics' ? undefined : activeValPayload,
						values_top: activeTopPayload,
						values_cases: mode === 'politics' ? undefined : activeCasesPayload,
						politics_answers: mode === 'values' ? undefined : activePolPayload,
						items: payloadItems,
						replace_items: true
					}
				});
				if (error || !res?.profile) {
					submitError = error?.detail || 'Could not save your changes.';
					return;
				}
				saveReport({
					id: editId,
					edit_token: editToken,
					created_at: res.profile.created_at || new Date().toISOString(),
					updated_at: res.profile.updated_at || new Date().toISOString(),
					mode,
					length,
					label: formatDefaultLabel(items.map((i) => i.name))
				});
				clearDraft();
				await goto(`/r/${editId}`);
				return;
			}

			const { data: res, error } = await api.POST('/v1/profiles', {
				body: {
					quiz_version: 4,
					quiz_seed: quizSeed,
					mode,
					length,
					values_answers: mode === 'politics' ? undefined : activeValPayload,
					values_top: activeTopPayload,
					values_cases: mode === 'politics' ? undefined : activeCasesPayload,
					politics_answers: mode === 'values' ? undefined : activePolPayload,
					items: payloadItems
				}
			});
			if (error || !res?.profile) {
				submitError = error?.detail || 'Could not create your report right now.';
				return;
			}
			createdProfileId = res.profile.id;
			createdEditToken = res.edit_token || '';
			const ok =
				isStorageAvailable() &&
				saveReport({
					id: createdProfileId,
					edit_token: createdEditToken,
					created_at: res.profile.created_at || new Date().toISOString(),
					updated_at: res.profile.updated_at || new Date().toISOString(),
					mode,
					length,
					label: formatDefaultLabel(items.map((i) => i.name))
				});
			savedOnDevice = ok;
			clearDraft();
			goStep('done');
		} catch {
			submitError = 'Network error while building your report.';
		} finally {
			submitting = false;
		}
	}

	const shareUrl = $derived(
		browser && createdProfileId ? `${window.location.origin}/r/${createdProfileId}` : `/r/${createdProfileId}`
	);
	const editUrl = $derived(
		browser && createdProfileId && createdEditToken
			? `${window.location.origin}/r/${createdProfileId}#edit=${encodeURIComponent(createdEditToken)}`
			: ''
	);

	async function copyText(text: string, which: 'share' | 'edit') {
		if (!browser || !text) return;
		let ok = false;
		try {
			if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
				await navigator.clipboard.writeText(text);
				ok = true;
			}
		} catch {
			ok = false;
		}
		if (!ok) {
			try {
				const ta = document.createElement('textarea');
				ta.value = text;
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
			if (which === 'share') {
				copiedShare = true;
				setTimeout(() => (copiedShare = false), 2000);
			} else {
				copiedEdit = true;
				setTimeout(() => (copiedEdit = false), 2000);
			}
		}
	}

	const topRatedValues = $derived.by(() => {
		return activeValuesQuestions
			.filter((q) => (valuesAnswers[q.issue_code] ?? 0) === 2)
			.slice(0, 4)
			.map((q) => ({
				id: q.issue_code,
				text: `${q.label || humanizeIssue(q.issue_code)} · A lot`
			}));
	});

	const matchedItems = $derived(items.filter((it) => it.entity_id !== null));
	const ambiguousItems = $derived(
		items.filter((it) => it.entity_id === null && (it.candidates?.length ?? 0) > 0)
	);
	const unmatchedItems = $derived(
		items.filter((it) => it.entity_id === null && (it.candidates?.length ?? 0) === 0)
	);

	const activeSuggestions = $derived(searchQuery.trim().length >= 2 ? searchResults : catResults);
	const selectedCatName = $derived(
		topCategories.find((c) => c.code === selectedCat)?.name || 'Popular'
	);
	const currentValueQuestion = $derived(activeValuesQuestions[qIndex] ?? activeValuesQuestions[0] ?? null);
	const currentPoliticsStatement = $derived(
		activePoliticsStatements[qIndex] ?? activePoliticsStatements[0] ?? null
	);
	const hasFixedMobileBar = $derived(
		step === 'values' || step === 'politics' || step === 'stuff' || step === 'check'
	);
</script>

<svelte:head>
	<title>{editMode ? 'Edit your answers' : 'Take the quiz'} · corpoethics</title>
</svelte:head>

<main class="wrap quiz-main" class:has-mobile-bar={hasFixedMobileBar}>
	{#if editLoadError}
		<section class="card-shadow notice-box" role="alert">
			<h1 class="display notice-title">Can’t edit this report from here</h1>
			<p>{editLoadError}</p>
			<div class="notice-actions">
				<button
					type="button"
					class="btn btn-primary"
					onclick={() => {
						editLoadError = '';
						editId = null;
						step = 'start';
					}}
				>
					Start a new quiz
				</button>
				<a href="/" class="btn btn-secondary">Back home</a>
			</div>
		</section>
	{:else if loadingEdit}
		<section class="card-shadow notice-box" aria-live="polite">
			<h1 class="display notice-title">Loading your saved answers…</h1>
		</section>
	{:else if step === 'start'}
		<div class="start-grid">
			<section class="start-copy">
				<div class="eyebrow">The corpoethics quiz</div>
				<h1 class="display start-h1">Who’s really behind the stuff you buy?</h1>
				<p class="start-lead">
					Answer a few questions about what you care about and add the brands you use. We’ll trace
					who owns them and show how well they match your answers.
				</p>
				<div class="start-points">
					<div class="start-point">
						<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1" />
							<path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" />
						</svg>
						<span>No account. Your report lives at a private link.</span>
					</div>
				</div>
			</section>

			<section aria-label="Set up your quiz" class="card-shadow setup-card">
				<fieldset class="setup-group">
					<legend class="display setup-legend">What do you want to compare?</legend>
					<div class="mode-list">
						{#each availableModes as m (m.id)}
							<button
								type="button"
								class="mode-pill"
								class:selected={mode === m.id}
								aria-pressed={mode === m.id}
								onclick={() => (mode = m.id)}
							>
								<span class="radio-ring" aria-hidden="true">
									<span class="radio-dot"></span>
								</span>
								<span class="mode-text">
									<span class="mode-label">{m.label}</span>
									<span class="mode-desc">{m.desc}</span>
								</span>
							</button>
						{/each}
					</div>
				</fieldset>

				<fieldset class="setup-group">
					<legend class="display setup-legend">How long?</legend>
					<div class="length-grid">
						{#each lengthCards as l (l.id)}
							<button
								type="button"
								class="length-card"
								class:selected={length === l.id}
								aria-pressed={length === l.id}
								onclick={() => (length = l.id)}
							>
								<span class="len-label">{l.label}</span>
								<span class="len-meta">{l.count}</span>
								<span class="len-meta">{l.time}</span>
							</button>
						{/each}
					</div>
				</fieldset>

				<button type="button" class="btn btn-primary btn-lg full-btn" onclick={startQuiz}>
					{editMode ? 'Continue editing' : 'Start the quiz'}
				</button>
			</section>
		</div>
	{:else}
		<!-- Step progress bar -->
		<div class="step-nav-wrap">
			<ol
				aria-label="Quiz steps"
				class="step-bar"
				style="grid-template-columns: repeat({visibleSteps.length}, minmax(0, 1fr))"
			>
				{#each visibleSteps as s, i (s.id)}
					{@const isCurrent = i === currentStepIndex}
					{@const isDone = i < currentStepIndex || step === 'done'}
					{@const clickable = canJumpToStep(s.id)}
					<li class="step-item">
						<button
							type="button"
							class="step-btn"
							class:current={isCurrent}
							class:clickable
							aria-current={isCurrent ? 'step' : undefined}
							disabled={!clickable && !isCurrent}
							onclick={() => jumpToStep(s.id)}
						>
							<span class="step-line" class:active={isCurrent} class:done={isDone}></span>
							<span class="step-label" class:active={isCurrent} class:done={isDone}>
								{i + 1}. {s.label}
							</span>
						</button>
					</li>
				{/each}
			</ol>
			{#if currentStepIndex >= 0}
				<p class="mobile-step-caption">
					Step {currentStepIndex + 1} of {visibleSteps.length} ·
					<span class="mobile-step-name">{visibleSteps[currentStepIndex]?.label}</span>
				</p>
			{/if}
		</div>

		{#if legacyEditNotice && step !== 'done'}
			<div class="legacy-banner" role="status">
				We updated the quiz to use real cases and real congressional bills. Your product list is
				still here — answer the updated questions below to refresh your report.
			</div>
		{/if}

		{#if step === 'values'}
			{#if isMobile && currentValueQuestion}
				{@const q = currentValueQuestion}
				{@const answered = valuesAnswers[q.issue_code] !== undefined}
				{@const isLast = qIndex === activeValuesQuestions.length - 1}
				<div class="mobile-q-shell">
					<h1 class="display mobile-q-h1">How much does this bother you?</h1>
					<div class="card-shadow mobile-q-card">
						<span class="mobile-q-counter">
							Issue {qIndex + 1} of {activeValuesQuestions.length} · {valuesAnsweredCount} answered
						</span>
						<p class="mobile-q-text">{q.label}</p>
						{#if q.plain}
							<p class="bill-plain">{q.plain}</p>
						{/if}
						{#if q.case}
							<div class="case-box" data-testid="quiz-case">
								<p class="case-headline">{q.case.headline}</p>
								<div class="case-meta">
									<span>{q.case.status_label}</span>
									{#if q.case.source_url}
										<a href={q.case.source_url} target="_blank" rel="noopener noreferrer">Source</a>
									{/if}
								</div>
							</div>
						{/if}
						<span class="mobile-q-topic">{issueGroupLabel(q.issue_code)}</span>
					</div>
					<fieldset class="mobile-q-opts">
						<legend class="sr-only">How much does {q.label} bother you?</legend>
						{#each valueChoices as [val, label] (val)}
							{@const selected = valuesAnswers[q.issue_code] === val}
							<button
								type="button"
								class="mobile-ans-pill"
								class:selected
								aria-pressed={selected}
								data-testid="quiz-issue-answer"
								onclick={() => {
									valuesAnswers = { ...valuesAnswers, [q.issue_code]: val };
								}}
							>
								{#if selected}
									<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="var(--mustard)" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="M5 12l5 5 9-10" />
									</svg>
								{/if}
								<span>{label}</span>
							</button>
						{/each}
					</fieldset>
					<p class="mobile-q-help">
						Answer every issue to continue; “Not much” is a fine answer.
					</p>
				</div>

				<div class="step-footer mobile-fixed-bar">
					<button type="button" class="btn btn-secondary btn-lg" onclick={mobileBackFromValues}>
						Back
					</button>
					<button
						type="button"
						class="btn btn-lg mobile-main-btn {answered ? 'btn-primary' : 'btn-locked'}"
						disabled={!answered}
						onclick={mobileNextFromValues}
					>
						{isLast ? 'Continue' : 'Next'}
					</button>
				</div>
			{:else}
				<div class="step-head">
					<h1 class="display step-h1">How much does this bother you?</h1>
					<p class="step-lead">
						Each issue shows a real example from our public sources. Answer every issue to continue;
						“Not much” is a fine answer.
					</p>
				</div>

				<div class="q-list">
					<div class="q-progress">
						{lengthTitle(length)} quiz · {valuesAnsweredCount} of {activeValuesQuestions.length} answered
					</div>
					{#each activeValuesQuestions as q (q.issue_code)}
						<fieldset class="q-row">
							<legend class="sr-only">How much does {q.label} bother you?</legend>
							<div class="q-prompt">
								<div class="q-text">{q.label}</div>
								{#if q.plain}
									<div class="bill-plain">{q.plain}</div>
								{/if}
								{#if q.case}
									<div class="case-box" data-testid="quiz-case">
										<p class="case-headline">{q.case.headline}</p>
										<div class="case-meta">
											<span>{q.case.status_label}</span>
											{#if q.case.source_url}
												<a href={q.case.source_url} target="_blank" rel="noopener noreferrer">
													Source
												</a>
											{/if}
										</div>
									</div>
								{/if}
								<div class="q-cat">{issueGroupLabel(q.issue_code)}</div>
							</div>
							<div class="val-opts">
								{#each valueChoices as [val, label] (val)}
									<button
										type="button"
										class="opt-pill"
										class:active={valuesAnswers[q.issue_code] === val}
										aria-pressed={valuesAnswers[q.issue_code] === val}
										data-testid="quiz-issue-answer"
										onclick={() => {
											valuesAnswers = { ...valuesAnswers, [q.issue_code]: val };
										}}
									>
										{label}
									</button>
								{/each}
							</div>
						</fieldset>
					{/each}
				</div>

				<div class="step-footer">
					<button
						type="button"
						class="btn btn-secondary btn-lg"
						onclick={() => goStep(editMode ? 'check' : 'stuff')}
					>
						{editMode ? 'Back to check' : 'Back'}
					</button>
					<div class="footer-right">
						<span class="left-text">
							{valuesComplete
								? 'All answered.'
								: `${activeValuesQuestions.length - valuesAnsweredCount} left to answer`}
						</span>
						<button
							type="button"
							class="btn btn-lg {valuesComplete ? 'btn-primary' : 'btn-locked'}"
							disabled={!valuesComplete}
							onclick={goNextFromValues}
						>
							Continue
						</button>
					</div>
				</div>
			{/if}
		{:else if step === 'top3'}
			<div class="step-head" data-testid="quiz-top3">
				<h1 class="display step-h1">Which 3 matter most?</h1>
				<p class="step-lead">
					You rated {aLotIssues.length} issues “A lot”. Pick up to 3 that should carry the most
					weight in your report, or skip to treat them evenly.
				</p>
			</div>

			<div class="q-list">
				<div class="q-progress">{valuesTop.length} of 3 picked (optional)</div>
				{#each aLotIssues as q (q.issue_code)}
					{@const picked = valuesTop.includes(q.issue_code)}
					<div class="q-row">
						<div class="q-prompt">
							<div class="q-text">{q.label}</div>
							{#if q.plain}
								<div class="bill-plain">{q.plain}</div>
							{/if}
						</div>
						<div class="val-opts">
							<button
								type="button"
								class="opt-pill"
								class:active={picked}
								aria-pressed={picked}
								disabled={!picked && valuesTop.length >= 3}
								onclick={() => toggleTopIssue(q.issue_code)}
							>
								{picked ? 'Top 3 ✓' : 'Pick as top 3'}
							</button>
						</div>
					</div>
				{/each}
			</div>

			<div class="step-footer">
				<button type="button" class="btn btn-secondary btn-lg" onclick={() => goStep('values')}>
					Back
				</button>
				<div class="footer-right">
					<button type="button" class="btn btn-primary btn-lg" onclick={goNextFromTop3}>
						{valuesTop.length > 0 ? 'Continue' : 'Skip'}
					</button>
				</div>
			</div>
		{:else if step === 'politics'}
			{#if isMobile && currentPoliticsStatement}
				{@const st = currentPoliticsStatement}
				{@const answered = politicsAnswers[st.id] !== undefined}
				{@const isLast = qIndex === activePoliticsStatements.length - 1}
				<div class="mobile-q-shell">
					<h1 class="display mobile-q-h1">Would you have voted yes on these bills?</h1>
					<div class="card-shadow mobile-q-card" data-testid="quiz-bill">
						<span class="mobile-q-counter">
							Bill {qIndex + 1} of {activePoliticsStatements.length} · {politicsAnsweredCount} answered
						</span>
						<p class="mobile-q-text">{st.title}</p>
						<p class="bill-plain">{st.plain}</p>
						<span class="mobile-q-topic">{st.topic || axisLabel(st.axis)}</span>
					</div>
					<fieldset class="mobile-q-opts">
						<legend class="sr-only">{st.title}</legend>
						{#each politicsChoices as [val, label] (val)}
							{@const selected = politicsAnswers[st.id] === val}
							<button
								type="button"
								class="mobile-ans-pill"
								class:skip={val === 'skip'}
								class:selected
								aria-pressed={selected}
								data-testid="quiz-bill-answer"
								onclick={() => {
									politicsAnswers = { ...politicsAnswers, [st.id]: val };
								}}
							>
								{#if selected}
									<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="var(--mustard)" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="M5 12l5 5 9-10" />
									</svg>
								{/if}
								<span>{label}</span>
							</button>
						{/each}
					</fieldset>
					<p class="mobile-q-help">
						We compare your answers with how the lawmakers each company’s PAC funded voted on these
						same bills. Choose “Not sure” to leave one out.
					</p>
				</div>

				<div class="step-footer mobile-fixed-bar">
					<button type="button" class="btn btn-secondary btn-lg" onclick={mobileBackFromPolitics}>
						Back
					</button>
					<button
						type="button"
						class="btn btn-lg mobile-main-btn {answered ? 'btn-primary' : 'btn-locked'}"
						disabled={!answered}
						onclick={mobileNextFromPolitics}
					>
						{isLast ? 'Continue' : 'Next'}
					</button>
				</div>
			{:else}
				<div class="step-head">
					<h1 class="display step-h1">Would you have voted yes on these bills?</h1>
					<p class="step-lead">
						These are real U.S. congressional bills. We compare your answers with how the lawmakers
						each company’s PAC funded actually voted. Choose “Not sure” to leave one out.
					</p>
				</div>

				<div class="q-list">
					<div class="q-progress">
						{lengthTitle(length)} quiz · {politicsAnsweredCount} of {activePoliticsStatements.length} answered
					</div>
					{#each activePoliticsStatements as st (st.id)}
						<fieldset class="q-row" data-testid="quiz-bill">
							<legend class="sr-only">{st.title}</legend>
							<div class="q-prompt">
								<div class="q-text">{st.title}</div>
								<div class="bill-plain">{st.plain}</div>
								<div class="q-cat">{st.topic || axisLabel(st.axis)}</div>
							</div>
							<div class="pol-opts">
								{#each politicsChoices as [val, label] (val)}
									<button
										type="button"
										class="pol-pill"
										class:skip={val === 'skip'}
										class:active={politicsAnswers[st.id] === val}
										aria-pressed={politicsAnswers[st.id] === val}
										data-testid="quiz-bill-answer"
										onclick={() => {
											politicsAnswers = { ...politicsAnswers, [st.id]: val };
										}}
									>
										{label}
									</button>
								{/each}
							</div>
						</fieldset>
					{/each}
				</div>

				<div class="step-footer">
					<button
						type="button"
						class="btn btn-secondary btn-lg"
						onclick={() => (editMode ? goStep('check') : goBackFromPolitics())}
					>
						{editMode ? 'Back to check' : 'Back'}
					</button>
					<div class="footer-right">
						<span class="left-text">
							{politicsComplete
								? 'All answered.'
								: `${activePoliticsStatements.length - politicsAnsweredCount} left to answer`}
						</span>
						<button
							type="button"
							class="btn btn-lg {politicsComplete ? 'btn-primary' : 'btn-locked'}"
							disabled={!politicsComplete}
							onclick={goNextFromPolitics}
						>
							Continue
						</button>
					</div>
				</div>
			{/if}
		{:else if step === 'stuff'}
			<div class="step-head">
				<h1 class="display step-h1">What do you use?</h1>
				<p class="step-lead">
					Add the brands you buy and how often. Things you use daily count more in your report.
				</p>
			</div>

			<div class="stuff-grid">
				<section class="stuff-left">
					<div class="field-block">
						<label for="add-brand" class="field-label">Add a brand or product</label>
						<form
							class="search-shell"
							onsubmit={(e) => {
								e.preventDefault();
								if (searchResults.length > 0 && searchResults[0].match_confidence >= 0.9) {
									toggleCandidate(searchResults[0]);
									searchQuery = '';
									searchResults = [];
								} else {
									addFreeTextItem();
								}
							}}
						>
							<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#6E5A48" stroke-width="2" stroke-linecap="round" aria-hidden="true">
								<circle cx="11" cy="11" r="7" />
								<path d="M20 20l-3.5-3.5" />
							</svg>
							<input
								id="add-brand"
								type="text"
								bind:value={searchQuery}
								oninput={handleSearchInput}
								placeholder="e.g. your coffee, phone, bank"
								autocomplete="off"
							/>
							{#if searchQuery.trim()}
								<button type="button" class="add-raw-btn" onclick={addFreeTextItem}>
									Add “{searchQuery.trim()}”
								</button>
							{/if}
						</form>
					</div>

					{#if topCategories.length > 0}
						<div class="field-block">
							<div class="field-label">Or browse by category</div>
							<div class="cat-pills">
								{#each topCategories as c (c.code)}
									<button
										type="button"
										class="cat-pill"
										class:active={selectedCat === c.code}
										aria-pressed={selectedCat === c.code}
										onclick={() => selectCategory(c.code)}
									>
										{c.name}
									</button>
								{/each}
							</div>
						</div>
					{/if}

					<div class="card-shadow suggest-card">
						<div class="suggest-head">
							{#if searchQuery.trim().length >= 2}
								{searching ? 'Searching…' : `Matches for “${searchQuery.trim()}”`}
							{:else}
								{loadingCat ? 'Loading…' : `Popular in ${selectedCatName}`}
							{/if}
						</div>
						{#if activeSuggestions.length === 0}
							<div class="suggest-empty">
								{#if searchQuery.trim().length >= 2 && !searching}
									No exact match found. Press Enter or click “Add” above to keep it on your list.
								{:else}
									Search for any brand, product, or company above.
								{/if}
							</div>
						{:else}
							{#each activeSuggestions as g (g.entity_id)}
								{@const added = isEntityAdded(g.entity_id)}
								<div class="suggest-row">
									<div class="suggest-info">
										<div class="suggest-name">{g.name}</div>
										<div class="suggest-sub">{g.kind}</div>
									</div>
									<button
										type="button"
										class="add-btn"
										class:added
										aria-label="{added ? 'Remove' : 'Add'} {g.name}"
										onclick={() => toggleCandidate(g)}
									>
										{added ? 'Added' : 'Add'}
									</button>
								</div>
							{/each}
						{/if}
					</div>
				</section>

				<section class="stuff-right">
					<div class="list-head">
						<h2>Your list</h2>
						<span class="list-count">{items.length} {items.length === 1 ? 'item' : 'items'}</span>
					</div>

					{#if items.length === 0}
						<div class="empty-list">
							Add at least one brand or product you buy regularly.
						</div>
					{:else}
						{#each items as it (it.id)}
							{#if it.entity_id}
								<div class="item-card">
									<div class="item-top">
										<div class="item-info">
											<div class="item-name">{it.name}</div>
											{#if it.chain}
												<div class="item-chain">{it.chain}</div>
											{/if}
										</div>
										<button
											type="button"
											class="icon-x"
											aria-label="Remove {it.name}"
											onclick={() => removeItem(it.id)}
										>
											<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
												<path d="M6 6l12 12M18 6L6 18" />
											</svg>
										</button>
									</div>
									<div role="group" aria-label="How often you use {it.name}" class="usage-grid">
										{#each usageOptions as u (u.id)}
											<button
												type="button"
												class="usage-pill"
												class:active={it.usage === u.id}
												aria-pressed={it.usage === u.id}
												onclick={() => setItemUsage(it.id, u.id)}
											>
												{u.label}
											</button>
										{/each}
									</div>
								</div>
							{:else}
								<div class="unmatched-card">
									<div class="item-info">
										<div class="item-name">{it.raw_input}</div>
										<div class="unmatched-note">
											We’ll check for matches on the next step — or keep it on your list and look again.
										</div>
									</div>
									<button
										type="button"
										class="icon-x"
										aria-label="Remove {it.raw_input}"
										onclick={() => removeItem(it.id)}
									>
										<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
											<path d="M6 6l12 12M18 6L6 18" />
										</svg>
									</button>
								</div>
							{/if}
						{/each}
					{/if}
				</section>
			</div>

			<div class="step-footer">
				<button type="button" class="btn btn-secondary btn-lg" onclick={goBackFromStuff}>
					Back
				</button>
				<div class="footer-right">
					{#if items.length === 0}
						<span class="left-text">Add at least 1 item to continue</span>
					{/if}
					<button
						type="button"
						class="btn btn-lg {items.length > 0 ? 'btn-primary' : 'btn-locked'}"
						disabled={items.length === 0}
						onclick={goNextFromStuff}
					>
						Continue
					</button>
				</div>
			</div>
		{:else if step === 'check'}
			<div class="step-head">
				<h1 class="display step-h1">Does this look right?</h1>
				<p class="step-lead">
					Check who we think owns each one, and fix anything that’s off.
				</p>
			</div>

			<div class="check-grid">
				<div class="check-left">
					{#each matchedItems as it (it.id)}
						<div class="check-card">
							<div class="check-row">
								<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#3B2A1E" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" class="check-ico">
									<path d="M5 12l5 5 9-10" />
								</svg>
								<div class="item-info">
									<div class="item-name">{it.name}</div>
									<div class="item-chain">{it.chain || 'Matched'} · Used {it.usage}</div>
								</div>
								<button
									type="button"
									class="change-btn"
									onclick={() => {
										changingItemId = changingItemId === it.id ? null : it.id;
										changeQuery = it.name;
										searchReplacement();
									}}
								>
									{changingItemId === it.id ? 'Close' : 'Change'}
								</button>
							</div>
							{#if changingItemId === it.id}
								<div class="inline-change">
									<input
										type="text"
										bind:value={changeQuery}
										oninput={searchReplacement}
										placeholder="Search replacement company or brand…"
										class="change-input"
									/>
									<div class="choice-grid">
										{#each changeResults as c (c.entity_id)}
											<button
												type="button"
												class="choice-pill"
												onclick={() => pickCandidateForItem(it.id, c)}
											>
												<span class="choice-name">{c.name}</span>
												<span class="choice-sub">{c.kind}</span>
											</button>
										{/each}
									</div>
								</div>
							{/if}
						</div>
					{/each}

					{#each ambiguousItems as it (it.id)}
						<div class="ambiguous-card">
							<div class="item-name">“{it.raw_input}”</div>
							<div class="ambiguous-prompt">Which one did you mean?</div>
							<div class="choice-grid">
								{#each it.candidates ?? [] as c (c.entity_id)}
									<button
										type="button"
										class="choice-pill"
										onclick={() => pickCandidateForItem(it.id, c)}
									>
										<span class="choice-name">{c.name}</span>
										<span class="choice-sub">{c.kind}</span>
									</button>
								{/each}
							</div>
						</div>
					{/each}

					{#each unmatchedItems as it (it.id)}
						<div class="unmatched-card">
							<div class="item-info">
								<div class="item-name">{it.raw_input}</div>
								<div class="unmatched-note">
									Not found yet. It won’t count toward your score until we match it.
								</div>
							</div>
						</div>
					{/each}
				</div>

				<aside class="card-shadow check-aside">
					<h2>Your answers</h2>
					<div class="aside-sec">
						<div class="aside-meta">Quiz setup</div>
						<div class="aside-val">
							{mode === 'both' ? 'Values and politics' : mode === 'politics' ? 'Politics' : 'Values'} · {lengthTitle(length)} quiz
						</div>
						<button type="button" class="aside-link" onclick={() => goStep('start')}>
							Change quiz type or length
						</button>
					</div>

					{#if mode === 'values' || mode === 'both'}
						<div class="aside-sec">
							<div class="aside-meta">Values · {length} quiz</div>
							<div class="aside-val">
								{valuesAnsweredCount} of {activeValuesQuestions.length} answered.
								{#if topRatedValues.length > 0}
									You care most about:
								{/if}
							</div>
							{#if topRatedValues.length > 0}
								<div class="chip-wrap">
									{#each topRatedValues as tv (tv.id)}
										<span class="chip chip-olive">{tv.text}</span>
									{/each}
								</div>
							{/if}
							<button type="button" class="aside-link" onclick={() => goStep('values')}>
								Edit values answers
							</button>
						</div>
					{/if}

					{#if mode === 'politics' || mode === 'both'}
						<div class="aside-sec">
							<div class="aside-meta">Politics · {length} quiz</div>
							<div class="aside-val">
								{politicsAnsweredCount} of {activePoliticsStatements.length} answered
								{#if politicsSkippedCount > 0}
									· {politicsSkippedCount} skipped
								{/if}
							</div>
							<button type="button" class="aside-link" onclick={() => goStep('politics')}>
								Edit political answers
							</button>
						</div>
					{/if}

					<div class="aside-sec">
						<div class="aside-meta">Your list</div>
						<div class="aside-val">
							{matchedItems.length} matched
							{#if ambiguousItems.length > 0}
								· {ambiguousItems.length} to pick
							{/if}
							{#if unmatchedItems.length > 0}
								· {unmatchedItems.length} not found
							{/if}
						</div>
						<button type="button" class="aside-link" onclick={() => goStep('stuff')}>
							Edit your list
						</button>
					</div>
				</aside>
			</div>

			{#if submitError}
				<div class="err-banner" role="alert">{submitError}</div>
			{/if}

			<div class="step-footer">
				<button
					type="button"
					class="btn btn-secondary btn-lg"
					onclick={() => {
						if (mode === 'politics' || mode === 'both') goStep('politics');
						else if (needsTop3) goStep('top3');
						else goStep('values');
					}}
				>
					Back
				</button>
				<button
					type="button"
					class="btn btn-primary btn-lg"
					disabled={submitting || items.length === 0}
					onclick={submitQuiz}
				>
					{#if submitting}
						{editMode ? 'Saving…' : 'Building report…'}
					{:else}
						{editMode ? 'Save changes' : 'See my report'}
					{/if}
				</button>
			</div>
		{:else if step === 'done'}
			<section class="card-shadow done-card">
				<div class="done-badge" aria-hidden="true">
					<svg width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="#3B2A1E" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
						<path d="M5 12l5 5 9-10" />
					</svg>
				</div>
				<h1 class="display step-h1">Your report is ready</h1>

				{#if savedOnDevice}
					<div class="saved-pill">Saved on this device</div>
					<p class="done-lead">
						Your report is saved on this browser under <strong>Your reports</strong>. Copy a link
						below if you want to share it or edit it on another device.
					</p>
				{:else}
					<div class="warn-pill">Not saved on this browser</div>
					<p class="done-lead">
						Your browser blocked local storage (for example in private browsing). Copy your private
						edit link now — there’s no account, so it’s the only way to edit or delete this report
						later.
					</p>
				{/if}

				<div class="link-field">
					<label for="share-link" class="field-label">Share link (view only)</label>
					<div class="link-row">
						<input
							id="share-link"
							type="text"
							readonly
							value={shareUrl}
							class="link-input"
							onclick={(e) => e.currentTarget.select()}
							onfocus={(e) => e.currentTarget.select()}
						/>
						<button
							type="button"
							class="copy-btn"
							onclick={() => copyText(shareUrl, 'share')}
						>
							{copiedShare ? 'Copied!' : 'Copy share link'}
						</button>
					</div>
				</div>

				{#if editUrl}
					<div class="link-field">
						<label for="edit-link" class="field-label">
							Private edit link (lets you edit on another device)
						</label>
						<div class="link-row">
							<input
								id="edit-link"
								type="text"
								readonly
								value={editUrl}
								class="link-input"
								onclick={(e) => e.currentTarget.select()}
								onfocus={(e) => e.currentTarget.select()}
							/>
							<button
								type="button"
								class="copy-btn copy-btn-secondary"
								onclick={() => copyText(editUrl, 'edit')}
							>
								{copiedEdit ? 'Copied!' : 'Copy private edit link'}
							</button>
						</div>
					</div>
				{/if}

				<p class="retention-note">
					Reports nobody opens for 12 months are deleted. You can delete yours any time from the
					report.
				</p>

				<a href="/r/{createdProfileId}" class="btn btn-primary btn-lg full-btn">Open my report</a>
			</section>
		{/if}
	{/if}
</main>

<style>
	.quiz-main {
		padding-top: 40px;
		padding-bottom: 72px;
		display: flex;
		flex-direction: column;
		gap: 32px;
	}

	.notice-box {
		max-width: 600px;
		margin: 24px auto;
		padding: 32px;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.notice-title {
		font-size: 32px;
		line-height: 1.1;
	}

	.notice-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 12px;
	}

	/* Start step */
	.start-grid {
		padding-top: 20px;
		display: flex;
		flex-wrap: wrap;
		gap: 56px;
		align-items: flex-start;
	}

	.start-copy {
		flex: 1 1 420px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 20px;
	}

	.start-h1 {
		font-size: clamp(38px, 5vw, 56px);
		line-height: 1.03;
		text-shadow: 3px 3px 0 var(--mustard);
	}

	.start-lead {
		font-size: 18px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	.start-points {
		display: flex;
		flex-direction: column;
		gap: 12px;
		margin-top: 8px;
	}

	.start-point {
		display: flex;
		gap: 12px;
		align-items: flex-start;
		font-size: 15px;
		line-height: 1.4;
	}

	.start-point svg {
		flex: none;
		margin-top: 2px;
	}

	.setup-card {
		flex: 1 1 440px;
		min-width: 0;
		padding: 28px;
		display: flex;
		flex-direction: column;
		gap: 24px;
	}

	.setup-group {
		border: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.setup-legend {
		font-size: 20px;
		padding: 0;
		margin-bottom: 10px;
	}

	.mode-list {
		display: grid;
		grid-auto-rows: 1fr;
		gap: 10px;
	}

	.mode-pill {
		min-height: 64px;
		height: 100%;
		border-radius: 999px;
		border: 1.5px solid var(--line);
		background: var(--card);
		display: flex;
		align-items: center;
		gap: 14px;
		padding: 10px 16px;
		text-align: left;
		color: var(--ink);
	}

	.mode-pill.selected {
		border-color: var(--ink);
		background: var(--selected-soft);
	}

	.radio-ring {
		width: 20px;
		height: 20px;
		border-radius: 50%;
		border: 2px solid var(--control);
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
	}

	.mode-pill.selected .radio-ring {
		border-color: var(--ink);
	}

	.radio-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		background: transparent;
	}

	.mode-pill.selected .radio-dot {
		background: var(--ink);
	}

	.mode-text {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.mode-label {
		font-size: 16px;
		font-weight: 600;
	}

	.mode-desc {
		font-size: 13px;
		line-height: 1.4;
		color: var(--muted);
	}

	.length-grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 8px;
	}

	.length-card {
		min-height: 76px;
		border-radius: 12px;
		border: 1.5px solid var(--line);
		background: var(--card);
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		justify-content: center;
		gap: 4px;
		padding: 10px 14px;
		text-align: left;
	}

	.length-card.selected {
		border-color: var(--ink);
		background: var(--selected-soft);
	}

	.len-label {
		font-size: 16px;
		font-weight: 600;
	}

	.len-meta {
		font-size: 13px;
		color: var(--muted);
	}

	.full-btn {
		width: 100%;
	}

	/* Progress bar */
	.step-bar {
		list-style: none;
		padding: 0;
		display: grid;
		gap: 8px;
	}

	.step-item {
		display: flex;
		min-width: 0;
	}

	.step-btn {
		width: 100%;
		padding: 6px 0;
		margin: -6px 0;
		border: none;
		border-radius: 6px;
		background: transparent;
		display: flex;
		flex-direction: column;
		align-items: stretch;
		gap: 8px;
		text-align: left;
		cursor: default;
	}

	.step-btn.clickable {
		cursor: pointer;
	}

	.step-line {
		display: block;
		height: 4px;
		border-radius: 2px;
		background: var(--line);
		transition: background 140ms, transform 140ms;
		transform-origin: center;
	}

	.step-line.done {
		background: var(--ink);
	}

	.step-line.active {
		background: var(--orange-2);
	}

	.step-label {
		font-size: 13px;
		line-height: 1.3;
		font-weight: 500;
		color: var(--muted);
		transition: color 140ms;
	}

	.step-label.done,
	.step-label.active {
		color: var(--ink);
	}

	.step-label.active {
		font-weight: 600;
	}

	.step-btn.clickable:hover .step-line {
		background: var(--orange);
		transform: scaleY(1.5);
	}

	.step-btn.clickable:hover .step-label {
		color: var(--orange);
	}

	/* Step headers */
	.step-head {
		display: flex;
		flex-direction: column;
		gap: 8px;
		max-width: 640px;
	}

	.step-h1 {
		font-size: clamp(32px, 4.5vw, 40px);
		line-height: 1.08;
	}

	.step-lead {
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	/* Questions (Values + Politics) */
	.q-list {
		display: flex;
		flex-direction: column;
	}

	.q-progress {
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
		padding: 0 4px 12px;
		border-bottom: 1px solid var(--line);
	}

	.q-row {
		margin: 0;
		border: none;
		border-bottom: 1px solid var(--line);
		padding: 16px 4px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px 24px;
	}

	.q-prompt {
		flex: 1 1 340px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.q-text {
		font-size: 16px;
		font-weight: 500;
		line-height: 1.35;
	}

	.q-cat {
		font-size: 12px;
		color: var(--muted);
	}

	.val-opts {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.opt-pill {
		min-height: 44px;
		min-width: 92px;
		padding: 0 12px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 13px;
		font-weight: 600;
	}

	.opt-pill.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.pol-opts {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.pol-pill {
		width: 78px;
		min-height: 48px;
		padding: 4px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 11px;
		line-height: 1.2;
		font-weight: 600;
		flex: none;
	}

	.pol-pill.skip {
		margin-left: 12px;
		border-style: dashed;
	}

	.pol-pill.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.pol-pill.skip.active {
		background: var(--ink-2);
		border-color: var(--ink-2);
	}

	/* Your stuff */
	.stuff-grid {
		display: flex;
		flex-wrap: wrap;
		gap: 32px;
		align-items: flex-start;
	}

	.stuff-left {
		flex: 1 1 400px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.stuff-right {
		flex: 1 1 480px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.field-block {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.field-label {
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
	}

	.search-shell {
		min-height: 52px;
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 4px 8px 4px 14px;
		background: var(--card);
		border: 1.5px solid var(--ink);
		border-radius: 12px;
	}

	.search-shell input {
		flex: 1;
		min-width: 0;
		border: none;
		outline: none;
		background: transparent;
		font-size: 16px;
		color: var(--ink);
	}

	.add-raw-btn {
		min-height: 38px;
		padding: 0 12px;
		border-radius: 999px;
		border: 1.5px solid var(--ink);
		background: var(--selected-soft);
		font-size: 13px;
		font-weight: 600;
		white-space: nowrap;
	}

	.cat-pills {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.cat-pill {
		min-height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 14px;
		font-weight: 500;
	}

	.cat-pill.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.suggest-card {
		border-radius: 14px;
		overflow: hidden;
	}

	.suggest-head {
		padding: 14px 16px 8px;
		font-size: 13px;
		font-weight: 600;
		color: var(--muted);
	}

	.suggest-empty {
		padding: 14px 16px 18px;
		font-size: 14px;
		color: var(--muted);
		border-top: 1px solid var(--fill);
	}

	.suggest-row {
		min-height: 60px;
		padding: 8px 10px 8px 16px;
		display: flex;
		align-items: center;
		gap: 12px;
		border-top: 1px solid var(--fill);
	}

	.suggest-info {
		flex: 1;
		min-width: 0;
	}

	.suggest-name {
		font-size: 15px;
		font-weight: 600;
	}

	.suggest-sub {
		font-size: 12px;
		color: var(--muted);
		text-transform: capitalize;
	}

	.add-btn {
		min-height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 14px;
		font-weight: 600;
	}

	.add-btn.added {
		background: var(--olive-soft);
		color: var(--olive-ink);
		border-color: var(--olive);
	}

	.list-head {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
	}

	.list-head h2 {
		font-size: 16px;
		font-weight: 600;
	}

	.list-count {
		font-size: 13px;
		color: var(--muted);
	}

	.empty-list {
		border: 1.5px dashed var(--control);
		border-radius: 12px;
		padding: 24px 16px;
		font-size: 14px;
		color: var(--muted);
		text-align: center;
	}

	.item-card {
		background: var(--card);
		border: 1px solid var(--line);
		border-radius: 12px;
		padding: 10px 8px 12px 16px;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.item-top {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.item-info {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.item-name {
		font-size: 15px;
		font-weight: 600;
	}

	.item-chain {
		font-size: 12px;
		color: var(--muted);
	}

	.icon-x {
		width: 44px;
		height: 44px;
		border: none;
		background: transparent;
		color: var(--muted);
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 0;
		flex: none;
	}

	.usage-grid {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		gap: 6px;
		padding-right: 8px;
	}

	.usage-pill {
		min-height: 44px;
		border-radius: 999px;
		border: 1px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 13px;
		font-weight: 600;
		padding: 0;
	}

	.usage-pill.active {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
	}

	.unmatched-card {
		border: 1px dashed var(--control);
		border-radius: 12px;
		padding: 12px 12px 12px 16px;
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.unmatched-note {
		font-size: 12px;
		line-height: 1.35;
		color: var(--orange);
	}

	/* Check step */
	.check-grid {
		display: flex;
		flex-wrap: wrap;
		gap: 32px;
		align-items: flex-start;
	}

	.check-left {
		flex: 999 1 540px;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.check-card {
		background: var(--card);
		border: 1px solid var(--line);
		border-radius: 12px;
		padding: 8px 10px 8px 16px;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.check-row {
		display: flex;
		align-items: center;
		gap: 12px;
	}

	.check-ico {
		flex: none;
	}

	.change-btn {
		min-height: 44px;
		padding: 0 14px;
		border: none;
		background: transparent;
		color: var(--ink);
		font-size: 14px;
		font-weight: 600;
	}

	.inline-change {
		padding: 8px 6px 8px 0;
		border-top: 1px solid var(--fill);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.change-input {
		height: 44px;
		padding: 0 12px;
		border-radius: 10px;
		border: 1.5px solid var(--control);
		background: var(--paper);
		font-size: 14px;
	}

	.ambiguous-card {
		background: var(--card);
		border: 1.5px solid var(--orange);
		border-radius: 12px;
		padding: 16px;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.ambiguous-prompt {
		font-size: 14px;
		color: var(--orange);
		font-weight: 600;
	}

	.choice-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 220px), 1fr));
		gap: 8px;
	}

	.choice-pill {
		min-height: 54px;
		border-radius: 999px;
		border: 1.5px solid var(--line);
		background: var(--card);
		text-align: left;
		padding: 8px 14px;
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 2px;
	}

	.choice-pill:hover {
		border-color: var(--ink);
		background: var(--selected-soft);
	}

	.choice-name {
		font-size: 14px;
		font-weight: 600;
	}

	.choice-sub {
		font-size: 12px;
		color: var(--muted);
		text-transform: capitalize;
	}

	.check-aside {
		flex: 1 1 280px;
		min-width: 0;
		padding: 20px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.check-aside h2 {
		font-size: 16px;
		font-weight: 600;
	}

	.aside-sec {
		border-top: 1px solid var(--fill);
		padding-top: 12px;
		display: flex;
		flex-direction: column;
		gap: 6px;
		align-items: flex-start;
	}

	.aside-sec:first-of-type {
		border-top: none;
		padding-top: 0;
	}

	.aside-meta {
		font-size: 12px;
		font-weight: 600;
		color: var(--muted);
	}

	.aside-val {
		font-size: 14px;
	}

	.chip-wrap {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.aside-link {
		background: none;
		border: none;
		padding: 6px 0;
		font-size: 14px;
		font-weight: 600;
		color: var(--ink);
		text-decoration: underline;
	}

	.aside-link:hover {
		color: var(--orange);
	}

	.err-banner {
		padding: 12px 16px;
		border-radius: 12px;
		background: var(--rust-soft);
		color: var(--rust);
		font-size: 14px;
		font-weight: 600;
	}

	/* Footer nav */
	.step-footer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		border-top: 1px solid var(--line);
		padding-top: 24px;
	}

	.footer-right {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 16px;
	}

	.left-text {
		font-size: 14px;
		color: var(--muted);
	}

	.btn-locked {
		background: var(--fill);
		border: 2px dashed var(--control);
		color: var(--muted);
		box-shadow: none;
	}

	/* Done step */
	.done-card {
		align-self: center;
		width: 100%;
		max-width: 600px;
		padding: 36px;
		display: flex;
		flex-direction: column;
		gap: 18px;
	}

	.done-badge {
		width: 56px;
		height: 56px;
		border-radius: 50%;
		background: var(--olive-soft);
		display: flex;
		align-items: center;
		justify-content: center;
	}

	.saved-pill {
		align-self: flex-start;
		padding: 4px 12px;
		border-radius: 999px;
		background: var(--olive-soft);
		color: var(--olive-ink);
		font-size: 13px;
		font-weight: 600;
	}

	.warn-pill {
		align-self: flex-start;
		padding: 4px 12px;
		border-radius: 999px;
		background: var(--orange-soft);
		color: var(--orange);
		font-size: 13px;
		font-weight: 600;
	}

	.done-lead {
		font-size: 16px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	.link-field {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.link-row {
		display: flex;
		gap: 8px;
		flex-wrap: wrap;
	}

	.link-input {
		flex: 1 1 240px;
		min-width: 0;
		height: 48px;
		border: 1px solid var(--control);
		border-radius: 10px;
		padding: 0 12px;
		font-size: 14px;
		background: var(--paper);
		color: var(--ink);
	}

	.copy-btn {
		height: 48px;
		padding: 0 18px;
		border: none;
		border-radius: 999px;
		background: var(--ink);
		color: var(--card);
		font-size: 14px;
		font-weight: 600;
		white-space: nowrap;
	}

	.copy-btn-secondary {
		background: var(--card);
		color: var(--ink);
		border: 1.5px solid var(--ink);
	}

	.retention-note {
		font-size: 13px;
		line-height: 1.5;
		color: var(--muted);
	}

	.mobile-step-caption {
		display: none;
	}

	.mobile-q-shell {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.mobile-q-h1 {
		font-size: 28px;
		line-height: 1.1;
		letter-spacing: -0.8px;
	}

	.mobile-q-card {
		border-radius: 18px;
		padding: 16px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.mobile-q-counter {
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 1.2px;
		text-transform: uppercase;
		color: var(--muted);
	}

	.mobile-q-text {
		font-size: 18px;
		line-height: 1.4;
		font-weight: 600;
		color: var(--ink);
	}

	.mobile-q-topic {
		font-size: 13px;
		color: var(--muted);
	}

	.mobile-q-opts {
		margin: 0;
		padding: 0;
		border: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.mobile-ans-pill {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		width: 100%;
		min-height: 46px;
		padding: 0 16px;
		border-radius: 999px;
		font-size: 15px;
		font-weight: 600;
		background: var(--card);
		color: var(--ink);
		border: 1.5px solid var(--control);
		box-sizing: border-box;
	}

	.mobile-ans-pill.skip {
		border-style: dashed;
	}

	.mobile-ans-pill.selected {
		background: var(--ink);
		color: var(--card);
		border-color: var(--ink);
		border-style: solid;
	}

	.mobile-q-help {
		font-size: 13.5px;
		line-height: 1.5;
		color: var(--muted);
	}

	@media (max-width: 899px) {
		.quiz-main {
			padding: 10px 20px 32px;
			gap: 18px;
		}

		.quiz-main.has-mobile-bar {
			padding-bottom: calc(116px + env(safe-area-inset-bottom, 0px));
		}

		/* Start step */
		.start-grid {
			padding-top: 16px;
			flex-direction: column;
			gap: 26px;
		}

		.start-copy {
			flex: 1 1 auto;
			gap: 12px;
		}

		.start-h1 {
			font-size: 38px;
			line-height: 1.05;
			letter-spacing: -1px;
		}

		.start-lead {
			font-size: 16px;
		}

		.start-points {
			margin-top: 0;
		}

		.start-point {
			gap: 10px;
			font-size: 14px;
			align-items: center;
		}

		.start-point svg {
			width: 16px;
			height: 16px;
			margin-top: 0;
		}

		.setup-card {
			flex: 1 1 auto;
			width: 100%;
			padding: 20px 16px;
			gap: 22px;
		}

		.mode-pill {
			border-radius: 32px;
			padding: 12px 18px;
		}

		.length-grid {
			grid-template-columns: repeat(3, minmax(0, 1fr));
			gap: 8px;
		}

		.length-card {
			min-height: 76px;
			padding: 10px 12px;
			gap: 1px;
		}

		/* Step bar */
		.step-nav-wrap {
			display: flex;
			flex-direction: column;
			gap: 8px;
		}

		.step-bar {
			gap: 6px;
		}

		.step-btn {
			height: 44px;
			margin: -18px 0;
			padding: 0;
			justify-content: center;
			gap: 0;
		}

		.step-label {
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

		.mobile-step-caption {
			display: block;
			margin: 0;
			font-size: 13px;
			font-weight: 500;
			color: var(--muted);
		}

		.mobile-step-name {
			color: var(--ink);
			font-weight: 600;
		}

		.step-h1 {
			font-size: 32px;
		}

		.step-lead {
			font-size: 15.5px;
		}

		/* Your stuff */
		.stuff-grid {
			flex-direction: column;
			gap: 22px;
		}

		.stuff-left,
		.stuff-right {
			flex: 1 1 auto;
			width: 100%;
		}

		.search-shell {
			border-radius: 14px;
		}

		.search-shell input {
			font-size: 17px;
			min-height: 44px;
		}

		.add-raw-btn {
			min-height: 44px;
		}

		.cat-pills {
			flex-wrap: nowrap;
			overflow-x: auto;
			-webkit-overflow-scrolling: touch;
			scrollbar-width: none;
			margin: 0 -20px;
			padding: 0 20px;
			gap: 8px;
		}

		.cat-pills::-webkit-scrollbar {
			display: none;
		}

		.cat-pill {
			flex: none;
			padding: 0 16px;
			font-size: 15px;
		}

		.item-card {
			padding: 14px 14px 14px 16px;
			border-radius: 16px;
		}

		.usage-grid {
			padding-right: 0;
		}

		/* Check step */
		.check-grid {
			flex-direction: column;
			gap: 22px;
		}

		.check-left,
		.check-aside {
			flex: 1 1 auto;
			width: 100%;
		}

		.aside-link {
			min-height: 44px;
			display: inline-flex;
			align-items: center;
		}

		/* Fixed bottom action bar */
		.step-footer {
			position: fixed;
			left: 0;
			right: 0;
			bottom: 0;
			z-index: 30;
			background: var(--paper);
			border-top: 1.5px solid var(--line);
			padding: 12px 20px calc(26px + env(safe-area-inset-bottom, 0px));
			flex-wrap: nowrap;
			gap: 10px;
		}

		.step-footer > .btn-secondary {
			flex: none;
		}

		.step-footer > .btn:not(.btn-secondary),
		.step-footer > .footer-right {
			flex: 1;
			min-width: 0;
		}

		.step-footer > .footer-right {
			gap: 0;
		}

		.step-footer > .footer-right .left-text {
			display: none;
		}

		.step-footer > .footer-right .btn {
			width: 100%;
		}

		.mobile-main-btn {
			flex: 1;
		}

		.btn-locked {
			background: transparent;
			border: 2px dashed var(--line);
			color: var(--muted);
			opacity: 1;
		}

		/* Done step */
		.done-card {
			padding: 24px 18px;
			gap: 16px;
		}

		.link-row {
			flex-direction: column;
		}

		.link-input {
			flex: none;
			width: 100%;
			font-size: 15px;
		}

		.copy-btn {
			width: 100%;
			font-size: 15px;
		}
	}
	.legacy-banner {
		padding: 12px 16px;
		border-radius: 12px;
		background: var(--selected-soft);
		border: 1.5px solid var(--ink);
		font-size: 14px;
		line-height: 1.45;
	}

	.bill-plain {
		font-size: 14px;
		line-height: 1.45;
		color: var(--muted);
		margin-top: 4px;
	}

	.case-box {
		margin-top: 8px;
		padding: 10px 12px;
		border-radius: 10px;
		background: var(--paper);
		border: 1px solid var(--line);
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.case-headline {
		font-size: 14px;
		line-height: 1.4;
		color: var(--ink);
	}

	.case-meta {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		font-size: 12px;
		color: var(--muted);
	}

	.case-meta a {
		font-weight: 600;
	}
</style>
