<script lang="ts">
	import { onMount, tick } from 'svelte';
	import type { PageData } from './$types';
	import PlotFrame from '$lib/map/PlotFrame.svelte';
	import CompanySidebar from '$lib/map/CompanySidebar.svelte';
	import ReportBanner from '$lib/map/ReportBanner.svelte';
	import { attachGestures } from '$lib/map/gestures';
	import { buildHitGrid, queryHitGrid, type HitItem } from '$lib/map/hitGrid';
	import { lockBodyScroll, trapFocus } from '$lib/focusTrap';
	import type { MapCompany, View } from '$lib/map/model';
	import {
		FIT_VIEW,
		clampView,
		displayName,
		distance,
		dotDiameter,
		fitBounds,
		maxZoomFor,
		money,
		monogram,
		nextZoom,
		placeLabels,
		panPixels,
		reveal,
		signed,
		ticks,
		viewBounds,
		zeroPos,
		zoomAt
	} from '$lib/map/model';

	let { data }: { data: PageData } = $props();

	// Desktop SVG coordinate space. On mobile we match the plot box 1:1 in CSS px
	// so circles stay round and touch dot minimums (6px) are exact CSS pixels.
	const VW = 900;
	const VH = 600;

	let isMobile = $state(false);
	let isTouch = $state(false);

	const companies = $derived(data.companies ?? []);
	const report = $derived(data.report);
	const you = $derived(report?.you ?? null);

	const mine = $derived.by(() => {
		const m = new Map<string, string[]>();
		for (const p of report?.placed ?? []) m.set(p.entity_id, p.products);
		return m;
	});

	const highlighted = $derived(
		data.highlight ? (companies.find((c) => c.slug === data.highlight) ?? null) : null
	);

	// ── view ────────────────────────────────────────────────────────────────
	const fit = $derived(
		fitBounds(
			companies,
			[you, highlighted].filter(Boolean) as { economy: number; choices: number }[]
		)
	);
	const maxZoom = $derived(maxZoomFor(fit));
	let view = $state<View>({ ...FIT_VIEW });
	const bounds = $derived(viewBounds(fit, view));
	const canPan = $derived(bounds.x1 - bounds.x0 < 200 || bounds.y1 - bounds.y0 < 200);

	let plotEl = $state<HTMLElement | null>(null);
	// The plot box clips (overflow: hidden, for the rounded frame), so a card that
	// overflows an edge is simply cut off rather than hanging over the page. Both the
	// card and the box are measured in CSS pixels, because the decision is about the
	// card's real size and the SVG's 900×600 units say nothing about it.
	let plotW = $state(0);
	let plotH = $state(0);
	// Seeded with a typical card rather than 0: at 0 the first hover would render the
	// card the wrong way round for one frame before the measurement arrived.
	let tipW = $state(170);
	let tipH = $state(96);
	let dragging = $state(false);
	let activeId = $state<string | null>(null);
	// The company the reader last picked on the plot, so the sidebar can bring its row
	// — and the link to its company page — into view.
	let focusId = $state<string | null>(null);

	// ── mobile transient axis labels (spec-v5) ──────────────────────────────
	let axisLabelsVisible = $state(false);
	let axisHideTimer: ReturnType<typeof setTimeout> | null = null;

	function showAxisLabels(keepOpen = false) {
		if (axisHideTimer) {
			clearTimeout(axisHideTimer);
			axisHideTimer = null;
		}
		axisLabelsVisible = true;
		if (!keepOpen) {
			axisHideTimer = setTimeout(() => {
				axisLabelsVisible = false;
				axisHideTimer = null;
			}, 1500);
		}
	}

	function scheduleHideAxisLabels() {
		if (axisHideTimer) {
			clearTimeout(axisHideTimer);
		}
		axisHideTimer = setTimeout(() => {
			axisLabelsVisible = false;
			axisHideTimer = null;
		}, 1500);
	}

	// ── touch selection, tap picker & live announcements (spec-v5) ──────────
	type SelectedTarget = { kind: 'company'; id: string } | { kind: 'you' };
	interface ClusterFocus {
		cx: number;
		cy: number;
		rx: number;
		ry: number;
		ids: Set<string>;
		total: number;
	}
	let selected = $state<SelectedTarget | null>(null);
	let selectedCardEl = $state<HTMLDivElement | null>(null);
	let picker = $state<{
		x: number;
		y: number;
		items: HitItem[];
		hitIds: Set<string>;
		total: number;
	} | null>(null);
	let pickerEl = $state<HTMLDivElement | null>(null);
	let pickerLayout = $state<{ left: number; top: number; maxHeight: number } | null>(null);
	let clusterFocus = $state<ClusterFocus | null>(null);
	let liveAnnouncement = $state('');
	let lastTouchTapAt = -Infinity;

	let viewAnimFrame: number | null = null;
	function cancelViewAnim() {
		if (viewAnimFrame !== null) {
			cancelAnimationFrame(viewAnimFrame);
			viewAnimFrame = null;
		}
	}

	function animateViewTo(target: View, durationMs = 280) {
		cancelViewAnim();
		const reduced =
			typeof window !== 'undefined' &&
			window.matchMedia('(prefers-reduced-motion: reduce)').matches;
		if (reduced || durationMs <= 0) {
			view = target;
			return;
		}
		const from: View = { ...view };
		const zoomRatio = target.zoom / from.zoom;
		const start = performance.now() - 16;

		function applyAt(now: number): boolean {
			const t = Math.min(1, Math.max(0, (now - start) / durationMs));
			const eased = 1 - (1 - t) ** 3;
			if (t >= 1) {
				view = target;
				viewAnimFrame = null;
				return true;
			}
			view = clampView(
				fit,
				{
					zoom: from.zoom * zoomRatio ** eased,
					panX: from.panX + (target.panX - from.panX) * eased,
					panY: from.panY + (target.panY - from.panY) * eased
				},
				maxZoom,
				true
			);
			return false;
		}

		if (applyAt(performance.now())) return;
		const step = (now: number) => {
			if (!applyAt(now)) {
				viewAnimFrame = requestAnimationFrame(step);
			}
		};
		viewAnimFrame = requestAnimationFrame(step);
	}

	// ── mobile company-list bottom sheet (spec-v5) ──────────────────────────
	const SHEET_PEEK_BASE = 72;
	const SHEET_OVERSCROLL = 64;
	const SHEET_ANIM_MS = 340;
	const SHEET_FLICK_VELOCITY = 0.35; // px/ms

	let sheetExpanded = $state(false);
	let sheetEl = $state<HTMLElement | null>(null);
	let sheetScrimEl = $state<HTMLElement | null>(null);
	let sheetToggleBtn = $state<HTMLButtonElement | null>(null);
	let sheetDragging = $state(false);
	let sheetAnimating = $state(false);
	let sheetAnimTimer: ReturnType<typeof setTimeout> | null = null;
	let lastSheetDragEndAt = -Infinity;

	const sheetActive = $derived(sheetExpanded || sheetDragging || sheetAnimating);

	function rubberBand(d: number, max: number): number {
		if (d <= 0) return 0;
		return (d * max) / (d + max * 2.2);
	}

	function measureSheetGeometry(el: HTMLElement) {
		const safeBottom = parseFloat(getComputedStyle(el).scrollPaddingBottom) || 0;
		const expandedTop = el.offsetTop;
		const collapsedOffset = Math.max(
			0,
			el.offsetHeight - SHEET_OVERSCROLL - SHEET_PEEK_BASE - safeBottom
		);
		return { expandedTop, collapsedOffset };
	}

	function startSheetAnimation() {
		if (sheetAnimTimer) {
			clearTimeout(sheetAnimTimer);
			sheetAnimTimer = null;
		}
		if (
			typeof window !== 'undefined' &&
			window.matchMedia('(prefers-reduced-motion: reduce)').matches
		) {
			sheetAnimating = false;
			return;
		}
		sheetAnimating = true;
		sheetAnimTimer = setTimeout(() => {
			sheetAnimating = false;
			sheetAnimTimer = null;
		}, SHEET_ANIM_MS + 60);
	}

	function onSheetTransitionEnd(e: TransitionEvent) {
		if (e.target !== sheetEl || e.propertyName !== 'transform') return;
		if (sheetAnimTimer) {
			clearTimeout(sheetAnimTimer);
			sheetAnimTimer = null;
		}
		sheetAnimating = false;
	}

	async function expandSheet(focusToggle = true) {
		picker = null;
		sheetDragging = false;
		if (sheetEl) sheetEl.style.transform = '';
		if (sheetScrimEl) sheetScrimEl.style.opacity = '';
		if (!sheetExpanded) {
			startSheetAnimation();
			sheetExpanded = true;
		}
		if (focusToggle) {
			await tick();
			sheetToggleBtn?.focus({ preventScroll: true });
		}
	}

	function collapseSheet(returnFocus = true) {
		sheetDragging = false;
		if (sheetEl) sheetEl.style.transform = '';
		if (sheetScrimEl) sheetScrimEl.style.opacity = '';
		if (!sheetExpanded) return;
		startSheetAnimation();
		sheetExpanded = false;
		if (returnFocus) {
			tick().then(() => sheetToggleBtn?.focus({ preventScroll: true }));
		}
	}

	function onSheetHeaderClick(e: MouseEvent) {
		if (sheetExpanded) return;
		if (performance.now() - lastSheetDragEndAt < 250) return;
		if ((e.target as Element | null)?.closest('button')) return;
		expandSheet(true);
	}

	$effect(() => {
		const card = selectedCardEl;
		const sheet = sheetEl;
		if (!isMobile || !selected || !card || sheetActive) return;
		const viewport = window.visualViewport;

		const revealCard = () => {
			const viewportBottom = (viewport?.offsetTop ?? 0) + (viewport?.height ?? window.innerHeight);
			const sheetTop = sheet?.getBoundingClientRect().top ?? viewportBottom;
			const overflow = card.getBoundingClientRect().bottom - Math.min(viewportBottom, sheetTop) + 8;
			if (overflow > 0) window.scrollBy({ top: Math.ceil(overflow), behavior: 'instant' });
		};

		const frame = requestAnimationFrame(revealCard);
		viewport?.addEventListener('resize', revealCard);
		window.addEventListener('resize', revealCard);
		return () => {
			cancelAnimationFrame(frame);
			viewport?.removeEventListener('resize', revealCard);
			window.removeEventListener('resize', revealCard);
		};
	});

	$effect(() => {
		if (!sheetExpanded || !sheetEl) return;
		const untrap = trapFocus(sheetEl);
		const unlock = lockBodyScroll();
		return () => {
			untrap();
			unlock();
		};
	});

	// ── marks (spec-v4 D11): per report, only what the reader clicked ───────
	const markKey = $derived(report ? `corpoethics.map.marked.v1:${report.profileId}` : null);
	let marked = $state<Set<string>>(new Set());

	$effect(() => {
		const key = markKey;
		if (!key) return;
		// Best effort: a private window or cleared storage must not break the page.
		try {
			const raw = localStorage.getItem(key);
			const ids: unknown = raw ? JSON.parse(raw) : [];
			if (Array.isArray(ids)) {
				const known = new Set(companies.map((c) => c.entity_id));
				marked = new Set(ids.filter((v): v is string => typeof v === 'string' && known.has(v)));
			}
		} catch {
			// ignore unreadable storage
		}
	});

	function toggleMark(c: MapCompany) {
		const next = new Set(marked);
		if (next.has(c.entity_id)) next.delete(c.entity_id);
		else next.add(c.entity_id);
		marked = next;
		// Only ever persist explicit clicks, and only against a report.
		if (!markKey) return;
		try {
			localStorage.setItem(markKey, JSON.stringify([...next]));
		} catch {
			// storage unavailable; the marks still work for this view
		}
	}

	// ── projection ──────────────────────────────────────────────────────────
	const svgW = $derived(isMobile && plotW > 0 ? plotW : VW);
	const svgH = $derived(isMobile && plotH > 0 ? plotH : VH);

	function sx(x: number): number {
		return ((x - bounds.x0) / (bounds.x1 - bounds.x0)) * svgW;
	}
	function sy(y: number): number {
		return ((bounds.y1 - y) / (bounds.y1 - bounds.y0)) * svgH;
	}
	const clampX = (v: number) => Math.max(6, Math.min(svgW - 6, v));
	const clampY = (v: number) => Math.max(6, Math.min(svgH - 6, v));

	const maxDollars = $derived(Math.max(1, ...companies.map((c) => c.dollars_mapped ?? 0)));

	function dotRadius(dollars: number): number {
		const base = dotDiameter(dollars, maxDollars);
		const diam = isMobile && isTouch ? Math.max(6, base) : base;
		return diam / 2;
	}

	interface Mark {
		c: MapCompany;
		x: number;
		y: number;
		r: number;
		outside: boolean;
		// Which way the dot was pinned (−1 low, +1 high, 0 in range), so a label on an
		// edge-pinned dot can read as a direction rather than as a position.
		offX: number;
		offY: number;
		isMine: boolean;
		isPin: boolean;
	}

	const marks = $derived.by<Mark[]>(() =>
		companies.map((c) => {
			const rawX = sx(c.economy);
			const rawY = sy(c.choices);
			return {
				c,
				x: clampX(rawX),
				y: clampY(rawY),
				r: dotRadius(c.dollars_mapped ?? 0),
				outside: rawX < 0 || rawX > svgW || rawY < 0 || rawY > svgH,
				offX: rawX < 0 ? -1 : rawX > svgW ? 1 : 0,
				offY: rawY < 0 ? -1 : rawY > svgH ? 1 : 0,
				isMine: mine.has(c.entity_id),
				isPin: highlighted?.entity_id === c.entity_id
			};
		})
	);

	const fieldMarks = $derived(marks.filter((m) => !m.isMine && !m.isPin));
	const mineMarks = $derived(marks.filter((m) => m.isMine));
	const pinMark = $derived(marks.find((m) => m.isPin) ?? null);
	const markedMarks = $derived(
		marks.filter((m) => marked.has(m.c.entity_id) && !m.isMine && !m.isPin)
	);

	const youPt = $derived.by(() => {
		if (!you) return null;
		const rawX = sx(you.economy);
		const rawY = sy(you.choices);
		return {
			x: clampX(rawX),
			y: clampY(rawY),
			outside: rawX < 0 || rawX > svgW || rawY < 0 || rawY > svgH
		};
	});

	// Spatial grid index of dot positions in CSS px relative to the plot box,
	// rebuilt whenever the view or plot dimensions change (spec-v5).
	const hitGrid = $derived.by(() => {
		const w = plotW || svgW;
		const h = plotH || svgH;
		const scaleX = w / svgW;
		const scaleY = h / svgH;
		const avgScale = (scaleX + scaleY) / 2;
		const items: HitItem[] = marks.map((m) => {
			const visualR = m.isPin ? 15 : m.isMine ? 10 : Math.max(m.outside ? 3 : 0, m.r);
			return {
				kind: 'company',
				id: m.c.entity_id,
				company: m.c,
				x: m.x * scaleX,
				y: m.y * scaleY,
				r: visualR * avgScale,
				outside: m.outside
			};
		});
		if (youPt) {
			items.push({
				kind: 'you',
				id: 'you',
				x: youPt.x * scaleX,
				y: youPt.y * scaleY,
				r: 13 * avgScale,
				outside: youPt.outside
			});
		}
		return buildHitGrid(items);
	});

	const selectedCompany = $derived.by(() => {
		const s = selected;
		if (!s || s.kind !== 'company') return null;
		return companies.find((c) => c.entity_id === s.id) ?? null;
	});
	const selectedMark = $derived.by(() => {
		const s = selected;
		if (!s || s.kind !== 'company') return null;
		return marks.find((m) => m.c.entity_id === s.id) ?? null;
	});
	const pickerMarks = $derived.by(() => {
		if (!picker) return [];
		const ids = new Set(picker.items.filter((i) => i.kind === 'company').map((i) => i.id));
		return marks.filter((m) => ids.has(m.c.entity_id));
	});
	const pickerHasYou = $derived(!!picker && picker.items.some((i) => i.kind === 'you'));

	const xTicks = $derived(ticks(bounds.x0, bounds.x1));
	const yTicks = $derived(ticks(bounds.y0, bounds.y1));
	const zeroX = $derived(zeroPos(bounds.x0, bounds.x1));
	const zeroY = $derived(zeroPos(bounds.y0, bounds.y1));

	// Placement is expensive enough that it should not run on every frame of a pinch,
	// so labels are computed from a view that settles 120ms after the last change.
	let settled = $state<View>({ ...FIT_VIEW });
	$effect(() => {
		const v = view;
		const t = setTimeout(() => (settled = v), 120);
		return () => clearTimeout(t);
	});

	// An edge-pinned dot keeps its name. Dropping it left the reader's own selection
	// anonymous at fit, which is exactly where the extremes are pinned; the caret sits
	// on the dot's side of the text and points off the window.
	function offLabel(m: Mark, name: string): string {
		if (!m.outside) return name;
		if (m.offX < 0) return `‹ ${name}`;
		if (m.offX > 0) return `${name} ›`;
		if (m.offY < 0) return `▴ ${name}`;
		return `${name} ▾`;
	}

	// Labels appear only for the companies the reader has selected: the ones they
	// marked (target button, persisted per report) plus the company they arrived
	// with (the ringed pin). Nothing is auto-labelled. Hidden while dragging so
	// they do not strobe.
	const labels = $derived.by(() => {
		if (dragging) return [];
		// Re-run when the view settles, not on every intermediate view.
		settled;
		const selectedForLabels = marks
			.filter((m) => marked.has(m.c.entity_id) || m.isPin)
			.map((m) => ({
				id: m.c.entity_id,
				text: offLabel(m, displayName(m.c.name)),
				x: m.x,
				y: m.y,
				r: m.r,
				mine: m.isMine
			}));
		// Only the fixed marks: placeLabels blocks each dot as it passes over it.
		const protect: { x: number; y: number; r: number }[] = [];
		if (youPt) protect.push({ x: youPt.x, y: youPt.y, r: 22 });
		if (pinMark) protect.push({ x: pinMark.x, y: pinMark.y, r: pinMark.r + 8 });
		return placeLabels(selectedForLabels, protect, svgW, svgH, selectedForLabels.length);
	});

	const active = $derived(
		activeId ? (companies.find((c) => c.entity_id === activeId) ?? null) : null
	);
	const activeMark = $derived(
		activeId ? (marks.find((m) => m.c.entity_id === activeId) ?? null) : null
	);

	// The card hangs above-right of its dot by default, and flips on whichever axis has
	// no room.
	const tipFlipX = $derived(
		!!activeMark && plotW > 0 && (activeMark.x / svgW) * plotW + tipW + 12 > plotW
	);
	const tipFlipY = $derived(
		!!activeMark && plotH > 0 && (activeMark.y / svgH) * plotH < tipH + 12
	);

	$effect(() => {
		const tap = picker;
		const panel = pickerEl;
		const plot = plotEl;
		const sheet = sheetEl;
		const card = isMobile ? null : plot?.closest('.map-card');
		if (!tap || !panel || !plot) return;

		const list = panel.querySelector('.picker-list');
		const zoomButton = panel.querySelector<HTMLElement>('.picker-zoom-btn');
		const viewport = window.visualViewport;
		const gutter = 8;
		const gap = 12;

		function positionPicker() {
			if (!panel || !plot || !tap || !list) return;
			const plotRect = plot.getBoundingClientRect();
			const cardRect = card?.getBoundingClientRect();
			const viewportTop = viewport?.offsetTop ?? 0;
			const viewportBottom = viewportTop + (viewport?.height ?? window.innerHeight);
			const topLimit = Math.max(viewportTop, cardRect?.top ?? viewportTop) + gutter;
			const bottomLimit = Math.min(
				viewportBottom,
				sheet?.getBoundingClientRect().top ?? viewportBottom,
				cardRect?.bottom ?? viewportBottom
			) - gutter;
			const anchorY = plotRect.top + tap.y;
			const above = Math.max(0, Math.min(anchorY - gap, bottomLimit) - topLimit);
			const below = Math.max(0, bottomLimit - Math.max(anchorY + gap, topLimit));
			const preferredHeight = list.scrollHeight + (zoomButton?.offsetHeight ?? 0) +
				(panel.offsetHeight - panel.clientHeight);
			const placeAbove = above >= preferredHeight || above >= below;
			const maxHeight = placeAbove ? above : below;
			const panelTop = placeAbove
				? Math.min(anchorY - gap, bottomLimit) - Math.min(preferredHeight, maxHeight)
				: Math.max(anchorY + gap, topLimit);

			const width = panel.offsetWidth;
			const viewportLeft = viewport?.offsetLeft ?? 0;
			const viewportRight = viewportLeft + (viewport?.width ?? window.innerWidth);
			const leftLimit = Math.max(plotRect.left, viewportLeft) + gutter;
			const rightLimit = Math.min(plotRect.right, viewportRight) - gutter;
			const left = Math.max(leftLimit, Math.min(plotRect.left + tap.x - width / 2, rightLimit - width));
			pickerLayout = { left: left - plotRect.left, top: panelTop - plotRect.top, maxHeight };
		}

		positionPicker();
		const observer = new ResizeObserver(positionPicker);
		observer.observe(plot);
		if (sheet) observer.observe(sheet);
		window.addEventListener('scroll', positionPicker);
		window.addEventListener('resize', positionPicker);
		viewport?.addEventListener('resize', positionPicker);
		viewport?.addEventListener('scroll', positionPicker);
		return () => {
			observer.disconnect();
			window.removeEventListener('scroll', positionPicker);
			window.removeEventListener('resize', positionPicker);
			viewport?.removeEventListener('resize', positionPicker);
			viewport?.removeEventListener('scroll', positionPicker);
			pickerLayout = null;
		};
	});

	// ── controls ────────────────────────────────────────────────────────────
	// The buttons and +/− snap to the next rung of the percentage ladder rather than
	// multiplying, so the readout stays on round numbers from any starting point —
	// including the arbitrary one a pinch leaves behind.
	function zoomStep(dir: 1 | -1) {
		cancelViewAnim();
		const target = nextZoom(view.zoom, dir, maxZoom);
		view = zoomAt(fit, view, target / view.zoom, 0.5, 0.5, maxZoom, true);
		showAxisLabels(false);
	}
	function doFit() {
		cancelViewAnim();
		clusterFocus = null;
		view = { ...FIT_VIEW };
		showAxisLabels(false);
	}
	function locate(c: MapCompany) {
		cancelViewAnim();
		clusterFocus = null;
		activeId = c.entity_id;
		focusId = c.entity_id;
		view = reveal(fit, view, c.economy, c.choices, maxZoom, true);
	}

	function selectHit(hit: HitItem) {
		picker = null;
		clusterFocus = null;
		if (hit.kind === 'you' && you) {
			selected = { kind: 'you' };
			liveAnnouncement = `Selected You. Economy ${signed(you.economy)}, personal choices ${signed(you.choices)}.`;
			return;
		}
		if (hit.kind === 'company') {
			selected = { kind: 'company', id: hit.company.entity_id };
			focusId = hit.company.entity_id;
			liveAnnouncement = `Selected ${displayName(hit.company.name)}. Economy ${signed(hit.company.economy)}, personal choices ${signed(hit.company.choices)}.`;
		}
	}

	function selectCompanyFromSheet(c: MapCompany) {
		cancelViewAnim();
		collapseSheet(false);
		clusterFocus = null;
		selected = { kind: 'company', id: c.entity_id };
		focusId = c.entity_id;
		view = reveal(fit, view, c.economy, c.choices, maxZoom, true);
		liveAnnouncement = `Selected ${displayName(c.name)}. Economy ${signed(c.economy)}, personal choices ${signed(c.choices)}.`;
	}

	function showSelectedOnMap() {
		if (!selectedCompany) return;
		cancelViewAnim();
		view = reveal(fit, view, selectedCompany.economy, selectedCompany.choices, maxZoom, true);
		showAxisLabels(false);
	}

	function zoomInFromPicker() {
		if (!picker) return;
		const w = plotW || svgW;
		const h = plotH || svgH;
		const fx = picker.x / w;
		const fy = picker.y / h;
		const dataX = bounds.x0 + (bounds.x1 - bounds.x0) * fx;
		const dataY = bounds.y1 - (bounds.y1 - bounds.y0) * fy;
		const rx = (22 / w) * (bounds.x1 - bounds.x0);
		const ry = (22 / h) * (bounds.y1 - bounds.y0);
		clusterFocus = {
			cx: dataX,
			cy: dataY,
			rx,
			ry,
			ids: picker.hitIds,
			total: picker.total
		};
		const fcx = (fit.x0 + fit.x1) / 2;
		const fcy = (fit.y0 + fit.y1) / 2;
		// Zoom x2.5 and center the tapped cluster (smaller zoom multiple = higher magnification).
		const targetView = clampView(
			fit,
			{
				zoom: view.zoom / 2.5,
				panX: dataX - fcx,
				panY: dataY - fcy
			},
			maxZoom,
			true
		);
		picker = null;
		animateViewTo(targetView);
		liveAnnouncement = `Zoomed in on ${clusterFocus.total} companies.`;
		showAxisLabels(false);
	}

	function handleTouchTap(x: number, y: number) {
		lastTouchTapAt = performance.now();
		activeId = null;
		if (picker) {
			picker = null;
			return;
		}
		const hits = queryHitGrid(hitGrid, x, y, 22);
		if (hits.length === 0) {
			selected = null;
			picker = null;
			clusterFocus = null;
			liveAnnouncement = 'Selection cleared.';
			return;
		}
		if (hits.length === 1) {
			selectHit(hits[0]);
			return;
		}
		picker = {
			x,
			y,
			items: hits.slice(0, 6),
			hitIds: new Set(hits.map((h) => h.id)),
			total: hits.length
		};
	}

	$effect(() => {
		const el = plotEl;
		if (!el) return;
		return attachGestures(el, {
			canPan: () => canPan,
			panBy: (dx, dy) => {
				cancelViewAnim();
				const r = el.getBoundingClientRect();
				view = panPixels(fit, view, dx, dy, r.width, r.height, maxZoom, true);
			},
			zoomAt: (f, fx, fy) => {
				cancelViewAnim();
				view = zoomAt(fit, view, f, fx, fy, maxZoom, true);
			},
			zoomStep,
			fit: doFit,
			onDragChange: (d) => (dragging = d),
			onInteract: () => showAxisLabels(true),
			onInteractEnd: () => scheduleHideAxisLabels(),
			onTouchTap: handleTouchTap
		});
	});

	// Clearing the hover is delayed; setting it is not.
	let clearTimer: ReturnType<typeof setTimeout> | null = null;

	function setActive(id: string | null) {
		if (clearTimer) {
			clearTimeout(clearTimer);
			clearTimer = null;
		}
		if (id) {
			activeId = id;
			return;
		}
		clearTimer = setTimeout(() => {
			clearTimer = null;
			activeId = null;
		}, 140);
	}

	$effect(() => () => {
		cancelViewAnim();
		if (clearTimer) clearTimeout(clearTimer);
		if (axisHideTimer) clearTimeout(axisHideTimer);
		if (sheetAnimTimer) clearTimeout(sheetAnimTimer);
	});

	const MOUSE_HIT_PAD_PX = 2;

	function nearestMouseHit(e: MouseEvent | PointerEvent, padPx = MOUSE_HIT_PAD_PX): HitItem | null {
		if (!plotEl) return null;
		const rect = plotEl.getBoundingClientRect();
		const x = e.clientX - rect.left;
		const y = e.clientY - rect.top;
		if (x < 0 || y < 0 || x > rect.width || y > rect.height) return null;
		const hits = queryHitGrid(hitGrid, x, y, padPx);
		return hits[0] ?? null;
	}

	function onPlotHover(e: PointerEvent | FocusEvent) {
		if (dragging || (e instanceof PointerEvent && e.pointerType === 'touch')) return;
		if (performance.now() - lastTouchTapAt < 500) return;
		const target = e.target as Element | null;
		if (target?.closest('.tip')) return;
		const el = target?.closest('[data-id]');
		if (el instanceof SVGElement || el instanceof HTMLElement) {
			setActive(el.dataset.id ?? null);
			return;
		}
		if (e instanceof PointerEvent) {
			const hit = nearestMouseHit(e);
			setActive(hit && hit.kind === 'company' ? hit.id : null);
		} else {
			setActive(null);
		}
	}

	function onPlotPointerMove(e: PointerEvent) {
		if (dragging || e.pointerType === 'touch') return;
		if (performance.now() - lastTouchTapAt < 500) return;
		const target = e.target as Element | null;
		if (target?.closest('.tip')) return;
		const el = target?.closest('[data-id]');
		if (el instanceof SVGElement || el instanceof HTMLElement) {
			setActive(el.dataset.id ?? null);
			return;
		}
		const hit = nearestMouseHit(e);
		setActive(hit && hit.kind === 'company' ? hit.id : null);
	}

	// Clicking a dot (or within MOUSE_HIT_PAD_PX of its edge) selects it on desktop mouse.
	// Touch taps are handled by onTouchTap.
	let pressAt: { x: number; y: number } | null = null;

	function onPlotClick(e: MouseEvent) {
		if (performance.now() - lastTouchTapAt < 500) return;
		const start = pressAt;
		pressAt = null;
		if (start && Math.hypot(e.clientX - start.x, e.clientY - start.y) > 5) return;
		if ((e.target as Element | null)?.closest('.tip')) return;
		const el = (e.target as Element | null)?.closest('[data-id]');
		let id = el instanceof SVGElement || el instanceof HTMLElement ? el.dataset.id : null;
		if (!id) {
			const hit = nearestMouseHit(e);
			if (hit && hit.kind === 'company') id = hit.id;
		}
		if (!id) return;
		const c = companies.find((x) => x.entity_id === id);
		focusId = id;
		if (!c || mine.has(id) || highlighted?.entity_id === id) return;
		toggleMark(c);
	}

	// Seamless touch drag for the mobile company-list bottom sheet.
	// Attached with { passive: false } so pulling the collapsed bar up or pulling
	// the expanded list down from scrollTop === 0 takes over smoothly without
	// scrolling the background page or bouncing the list.
	$effect(() => {
		const el = sheetEl;
		if (!el || !isMobile) return;

		let mode: 'idle' | 'pending' | 'sheet' | 'scroll' = 'idle';
		let startX = 0;
		let startY = 0;
		let dragOriginY = 0;
		let baseY = 0;
		let currentY = 0;
		let collapsedOffset = 0;
		let startedExpanded = false;
		let inScrollable: HTMLElement | null = null;
		let lastY = 0;
		let lastTime = 0;
		let velocityY = 0;

		const applyDragPosition = (y: number) => {
			currentY = y;
			el.style.transform = `translate3d(0, ${y}px, 0)`;
			if (sheetScrimEl && collapsedOffset > 0) {
				const progress = Math.max(0, Math.min(1, 1 - y / collapsedOffset));
				sheetScrimEl.style.opacity = String(progress);
			}
		};

		const reset = () => {
			mode = 'idle';
			inScrollable = null;
		};

		const onTouchStart = (e: TouchEvent) => {
			if (e.touches.length !== 1) {
				if (mode === 'sheet') finishDrag();
				else reset();
				return;
			}
			const target = e.target as Element | null;
			if (target?.closest('[role="listbox"]')) return;

			const t = e.touches[0];
			startX = t.clientX;
			startY = t.clientY;
			lastY = t.clientY;
			lastTime = performance.now();
			velocityY = 0;
			startedExpanded = sheetExpanded;
			inScrollable = (target?.closest('.rows-scroll') as HTMLElement | null) ?? null;
			mode = 'pending';
		};

		const beginSheetDrag = (t: Touch) => {
			const geom = measureSheetGeometry(el);
			collapsedOffset = geom.collapsedOffset;
			baseY = el.getBoundingClientRect().top - geom.expandedTop;
			dragOriginY = t.clientY;
			lastY = t.clientY;
			lastTime = performance.now();
			velocityY = 0;
			mode = 'sheet';
			el.classList.add('dragging');
			sheetScrimEl?.classList.add('dragging');
			sheetDragging = true;
			sheetAnimating = false;
			if (sheetAnimTimer) {
				clearTimeout(sheetAnimTimer);
				sheetAnimTimer = null;
			}
			applyDragPosition(baseY);
			if (startedExpanded && document.activeElement instanceof HTMLElement) {
				if (document.activeElement.tagName === 'INPUT') {
					document.activeElement.blur();
				}
			}
		};

		const onTouchMove = (e: TouchEvent) => {
			if (mode === 'idle' || mode === 'scroll') return;
			if (e.touches.length !== 1) {
				if (mode === 'sheet') finishDrag();
				else reset();
				return;
			}
			const t = e.touches[0];

			if (mode === 'pending') {
				const dx = t.clientX - startX;
				const dy = t.clientY - startY;
				if (Math.hypot(dx, dy) < 6) return;

				if (Math.abs(dx) > Math.abs(dy)) {
					mode = 'scroll';
					return;
				}

				if (!startedExpanded) {
					beginSheetDrag(t);
				} else if (inScrollable) {
					// Pull down from the top of the list seamlessly dismisses the sheet;
					// scrolling deeper in the list stays native.
					if (dy > 0 && inScrollable.scrollTop <= 0) {
						beginSheetDrag(t);
					} else {
						mode = 'scroll';
						return;
					}
				} else {
					beginSheetDrag(t);
				}
			}

			if (mode !== 'sheet') return;

			if (e.cancelable) e.preventDefault();

			const now = performance.now();
			const dt = now - lastTime;
			if (dt > 0) {
				const instantV = (t.clientY - lastY) / dt;
				velocityY = velocityY * 0.4 + instantV * 0.6;
				lastY = t.clientY;
				lastTime = now;
			}

			const rawY = baseY + (t.clientY - dragOriginY);
			const nextY =
				rawY < 0
					? -rubberBand(-rawY, 44)
					: rawY > collapsedOffset
						? collapsedOffset + rubberBand(rawY - collapsedOffset, 32)
						: rawY;
			applyDragPosition(nextY);
		};

		const finishDrag = () => {
			if (mode !== 'sheet') {
				reset();
				return;
			}
			const now = performance.now();
			// Decay stale velocity if finger paused before lifting.
			const effectiveV = now - lastTime > 100 ? 0 : velocityY;

			let nextExpanded = startedExpanded;
			if (effectiveV < -SHEET_FLICK_VELOCITY) {
				nextExpanded = true;
			} else if (effectiveV > SHEET_FLICK_VELOCITY) {
				nextExpanded = false;
			} else if (!startedExpanded) {
				const openThreshold = Math.min(100, collapsedOffset * 0.22);
				nextExpanded = collapsedOffset - currentY > openThreshold;
			} else {
				const closeThreshold = Math.min(120, collapsedOffset * 0.25);
				nextExpanded = currentY <= closeThreshold;
			}

			lastSheetDragEndAt = now;
			reset();
			el.classList.remove('dragging');
			sheetScrimEl?.classList.remove('dragging');
			el.style.transform = '';
			if (sheetScrimEl) sheetScrimEl.style.opacity = '';
			sheetDragging = false;
			startSheetAnimation();

			if (nextExpanded) {
				if (!sheetExpanded) {
					picker = null;
					sheetExpanded = true;
				}
			} else {
				if (sheetExpanded) {
					sheetExpanded = false;
				}
			}
		};

		el.addEventListener('touchstart', onTouchStart, { passive: true });
		el.addEventListener('touchmove', onTouchMove, { passive: false });
		el.addEventListener('touchend', finishDrag, { passive: true });
		el.addEventListener('touchcancel', finishDrag, { passive: true });
		return () => {
			el.removeEventListener('touchstart', onTouchStart);
			el.removeEventListener('touchmove', onTouchMove);
			el.removeEventListener('touchend', finishDrag);
			el.removeEventListener('touchcancel', finishDrag);
		};
	});

	onMount(() => {
		const mql = window.matchMedia('(max-width: 899px)');
		const touchMql = window.matchMedia('(pointer: coarse)');
		isMobile = mql.matches;
		isTouch = touchMql.matches || navigator.maxTouchPoints > 0;

		const onMql = (e: MediaQueryListEvent) => {
			isMobile = e.matches;
			view = clampView(fit, view, maxZoom, true);
			if (!e.matches) {
				sheetExpanded = false;
			}
		};
		const onTouchMql = (e: MediaQueryListEvent) => {
			isTouch = e.matches || navigator.maxTouchPoints > 0;
		};
		const onKeyDown = (e: KeyboardEvent) => {
			if (e.key !== 'Escape') return;
			if (sheetExpanded) {
				e.preventDefault();
				collapseSheet(true);
			} else if (picker) {
				e.preventDefault();
				picker = null;
			} else if (clusterFocus) {
				e.preventDefault();
				clusterFocus = null;
			}
		};
		const onDocPointerDown = (e: PointerEvent) => {
			if (!picker) return;
			const target = e.target as Element | null;
			if (target?.closest('[data-testid="map-tap-picker"]')) return;
			if (plotEl && plotEl.contains(target as Node)) return;
			picker = null;
		};

		mql.addEventListener('change', onMql);
		touchMql.addEventListener('change', onTouchMql);
		document.addEventListener('keydown', onKeyDown);
		document.addEventListener('pointerdown', onDocPointerDown);
		return () => {
			mql.removeEventListener('change', onMql);
			touchMql.removeEventListener('change', onTouchMql);
			document.removeEventListener('keydown', onKeyDown);
			document.removeEventListener('pointerdown', onDocPointerDown);
		};
	});
</script>

<svelte:head>
	<title>Political alignment map · corpoethics</title>
	<meta
		name="description"
		content="Where every company with federal corporate PAC giving sits on the economy and personal-choice axes."
	/>
	{#if report}
		<!-- A report URL carries the reader's political position. -->
		<meta name="robots" content="noindex" />
	{/if}
</svelte:head>

<main class="wrap map-page-main" id="main-content">
	<div class="page-head">
		<div class="eyebrow">Alignment map · {data.count} companies</div>
		{#if data.reportStatus === 'ok' && report}
			<!-- The reader's one way back, on the eyebrow row and unboxed. -->
			<a class="back-link" href="/r/{report.profileId}" data-testid="map-report"
				>← Back to your report</a
			>
		{:else if data.reportStatus === 'none'}
			<a class="mobile-quiz-link" href="/quiz">Take the quiz to add your dot →</a>
		{/if}
	</div>

	<ReportBanner {report} status={data.reportStatus} />

	{#if highlighted}
		<div class="highlight-note" data-testid="map-highlight">
			<span class="mono-badge" aria-hidden="true">{monogram(highlighted.name)}</span>
			<span>
				{#if data.highlightVia}
					<!-- The reader asked for a brand. The PAC belongs to the company that owns
					     it, so say whose dot this actually is. -->
					<strong>{data.highlightVia.name}</strong> is owned by
					<strong>{displayName(highlighted.name)}</strong>, which is the company that
					gives the money — it's the ringed dot. Economy
				{:else}
					Showing <strong>{displayName(highlighted.name)}</strong> among all {data.count} placed
					companies — it's the ringed dot. Economy
				{/if}
				<strong>{signed(highlighted.economy)}</strong>, personal choices
				<strong>{signed(highlighted.choices)}</strong>.
			</span>
		</div>
	{:else if data.highlight}
		<div class="highlight-note muted" data-testid="map-highlight-missing">
			That company isn't on this map. Only companies with a federal corporate PAC of their own
			are placed here, and a brand appears under whichever company owns it. The full map is
			below.
		</div>
	{/if}

	<div class="map-card">
		<section class="plot-col">
			<PlotFrame
				{bounds}
				{view}
				{maxZoom}
				hasYou={!!you}
				hasMine={mineMarks.length > 0}
				highlightName={highlighted ? displayName(highlighted.name) : null}
				onZoomIn={() => zoomStep(1)}
				onZoomOut={() => zoomStep(-1)}
				onFit={doFit}
			>
				{#snippet plot()}
					<div class="plot-wrap">
						<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
						<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
						<!-- svelte-ignore a11y_click_events_have_key_events -->
						<div
							class="plot-box"
							class:pannable={canPan}
							class:dragging
							class:hovering-dot={Boolean(activeId) && !dragging}
							bind:this={plotEl}
							bind:clientWidth={plotW}
							bind:clientHeight={plotH}
							data-testid="public-alignment-plot"
							data-x0={bounds.x0.toFixed(2)}
							data-x1={bounds.x1.toFixed(2)}
							data-y0={bounds.y0.toFixed(2)}
							tabindex="0"
							role="application"
							aria-roledescription="map"
							aria-label="Alignment map of {data.count} companies by economy (less to more government, left to right) and personal choices (less to more government, bottom to top). Drag, scroll, or use arrow keys to pan, plus and minus zoom, 0 fits. The company list names every company."
							onpointerover={onPlotHover}
							onpointermove={onPlotPointerMove}
							onmouseout={() => setActive(null)}
							onpointerdown={(e) => (pressAt = { x: e.clientX, y: e.clientY })}
							onclick={onPlotClick}
							onfocusin={onPlotHover}
							onfocusout={() => setActive(null)}
						>
							<svg class="plot-drawing" viewBox="0 0 {svgW} {svgH}" preserveAspectRatio="none" aria-hidden="true">
								<g stroke="var(--line-soft)" stroke-width="1" vector-effect="non-scaling-stroke">
									{#each xTicks as t (t.v)}
										{#if !t.zero}<line x1={sx(t.v)} y1="0" x2={sx(t.v)} y2={svgH} />{/if}
									{/each}
									{#each yTicks as t (t.v)}
										{#if !t.zero}<line x1="0" y1={sy(t.v)} x2={svgW} y2={sy(t.v)} />{/if}
									{/each}
								</g>

								<!-- True zero, drawn at exactly 0 rather than at whichever tick is nearest. -->
								<g stroke="var(--control)" stroke-width="2" vector-effect="non-scaling-stroke">
									{#if zeroX !== null}
										<line x1={(zeroX / 100) * svgW} y1="0" x2={(zeroX / 100) * svgW} y2={svgH} />
									{/if}
									{#if zeroY !== null}
										<line x1="0" y1={svgH - (zeroY / 100) * svgH} x2={svgW} y2={svgH - (zeroY / 100) * svgH} />
									{/if}
								</g>

								<!-- Field dots at 0.45 so overlapping companies darken where they pile up. -->
								<g fill="var(--ink-2)" fill-opacity="0.45">
									{#each fieldMarks as m (m.c.entity_id)}
										{#if !m.outside}
											<circle
												cx={m.x}
												cy={m.y}
												r={m.r}
												data-id={m.c.entity_id}
												data-testid="map-dot-{m.c.entity_id}"
												class="dot"
												class:active={activeId === m.c.entity_id}
												class:marked={marked.has(m.c.entity_id)}
												class:dimmed={!!clusterFocus && !clusterFocus.ids.has(m.c.entity_id)}
												class:focused={!!clusterFocus && clusterFocus.ids.has(m.c.entity_id)}
											/>
										{/if}
									{/each}
								</g>

								<!-- Outside the window: hollow, pinned to the edge rather than dropped. -->
								<g
									class="edge-dots"
									class:dimmed={!!clusterFocus}
									fill="none"
									stroke="var(--control)"
									stroke-width="1.5"
									vector-effect="non-scaling-stroke"
								>
									{#each fieldMarks as m (m.c.entity_id + '-o')}
										{#if m.outside}
											<circle
												cx={m.x}
												cy={m.y}
												r={Math.max(3, m.r)}
												data-id={m.c.entity_id}
												data-testid="map-dot-{m.c.entity_id}"
											/>
										{/if}
									{/each}
								</g>

								<!-- Data-space boundary ring around the cluster zoomed in from the tap picker. -->
								{#if clusterFocus}
									{@const cfCx = sx(clusterFocus.cx)}
									{@const cfCy = sy(clusterFocus.cy)}
									{@const cfRx = (clusterFocus.rx / (bounds.x1 - bounds.x0)) * svgW}
									{@const cfRy = (clusterFocus.ry / (bounds.y1 - bounds.y0)) * svgH}
									<ellipse
										class="cluster-ring"
										data-testid="map-cluster-ring"
										cx={cfCx}
										cy={cfCy}
										rx={cfRx}
										ry={cfRy}
										fill="var(--mustard)"
										fill-opacity="0.09"
										stroke="var(--ink)"
										stroke-opacity="0.55"
										stroke-width="1.75"
										stroke-dasharray="5 4"
										vector-effect="non-scaling-stroke"
										pointer-events="none"
									/>
								{/if}

								{#each markedMarks as m (m.c.entity_id + '-mk')}
									<circle
										cx={m.x}
										cy={m.y}
										r={m.r + 5}
										fill="none"
										stroke="var(--orange)"
										stroke-width="2.5"
										vector-effect="non-scaling-stroke"
									/>
								{/each}

								<!-- The reader's companies: the same target as "you", in orange. -->
								{#each mineMarks as m (m.c.entity_id)}
									<g class="mine" data-id={m.c.entity_id} data-testid="map-dot-{m.c.entity_id}">
										<circle cx={m.x} cy={m.y} r="10" fill="none" stroke="var(--orange)" stroke-width="2.5" vector-effect="non-scaling-stroke" />
										<circle cx={m.x} cy={m.y} r="5.5" fill={m.outside ? 'var(--orange-soft)' : 'var(--orange)'} />
									</g>
								{/each}

								{#if pinMark}
									<circle class="pin-ring" cx={pinMark.x} cy={pinMark.y} r="15" fill="none" stroke="var(--orange-2)" stroke-width="3" vector-effect="non-scaling-stroke" />
									<circle
										class="pin-core"
										cx={pinMark.x}
										cy={pinMark.y}
										r="5"
										fill="var(--orange-2)"
										data-id={pinMark.c.entity_id}
										data-testid="map-dot-{pinMark.c.entity_id}"
									/>
								{/if}

								{#each labels as l (l.id)}
									{#if l.leader}
										<line
											class="lbl-leader"
											x1={l.leader.x1}
											y1={l.leader.y1}
											x2={l.leader.x2}
											y2={l.leader.y2}
										/>
									{/if}
									<text class="lbl" class:mine={l.mine} x={l.x} y={l.y} text-anchor={l.anchor}>{l.text}</text>
								{/each}

								<!-- Candidate highlight rings while tap picker is open (spec-v5). -->
								{#each pickerMarks as m (m.c.entity_id + '-pk')}
									<circle
										cx={m.x}
										cy={m.y}
										r={(m.isPin ? 15 : m.isMine ? 10 : Math.max(3, m.r)) + 4}
										fill="none"
										stroke="var(--ink)"
										stroke-width="2"
										vector-effect="non-scaling-stroke"
									/>
								{/each}

								{#if youPt}
									{@const flipYouPill = youPt.x + 62 > svgW}
									<g class="you" data-testid="map-dot-you">
										{#if pickerHasYou}
											<circle cx={youPt.x} cy={youPt.y} r="17" fill="none" stroke="var(--ink)" stroke-width="2" vector-effect="non-scaling-stroke" />
										{/if}
										{#if selected?.kind === 'you'}
											<circle cx={youPt.x} cy={youPt.y} r="17" fill="none" stroke="var(--ink)" stroke-width="2.5" vector-effect="non-scaling-stroke" />
										{/if}
										<circle cx={youPt.x} cy={youPt.y} r="13" fill="none" stroke="var(--olive)" stroke-width="2.5" vector-effect="non-scaling-stroke" opacity={youPt.outside ? 0.7 : 1} />
										<circle cx={youPt.x} cy={youPt.y} r="7" fill="var(--olive)" opacity={youPt.outside ? 0.7 : 1} />
										<rect x={flipYouPill ? youPt.x - 60 : youPt.x + 18} y={youPt.y - 11} width="42" height="22" rx="11" fill="var(--olive)" />
										<text x={flipYouPill ? youPt.x - 51 : youPt.x + 27} y={youPt.y + 5} class="you-text">You</text>
									</g>
								{/if}

								<!-- Selected company dot redrawn on top with a 2.5px ink ring (spec-v5). -->
								{#if selectedMark}
									{@const sm = selectedMark}
									{@const baseR = sm.isPin ? 15 : sm.isMine ? 10 : Math.max(3, sm.r)}
									<g class="selected-top" pointer-events="none">
										{#if !sm.isMine && !sm.isPin}
											{#if sm.outside}
												<circle cx={sm.x} cy={sm.y} r={baseR} fill="var(--card)" stroke="var(--control)" stroke-width="1.5" vector-effect="non-scaling-stroke" />
											{:else}
												<circle cx={sm.x} cy={sm.y} r={baseR} fill={marked.has(sm.c.entity_id) ? 'var(--orange)' : 'var(--ink-2)'} />
											{/if}
										{/if}
										<circle
											cx={sm.x}
											cy={sm.y}
											r={baseR + 4}
											fill="none"
											stroke="var(--ink)"
											stroke-width="2.5"
											vector-effect="non-scaling-stroke"
										/>
									</g>
								{/if}
							</svg>

							<!-- Mobile transient axis labels: hidden at rest, shown while interacting (spec-v5). -->
							<div
								class="mobile-axis-labels"
								class:visible={axisLabelsVisible}
								aria-hidden="true"
								data-testid="map-axis-labels"
							>
								<span class="axis-chip axis-top" data-testid="map-axis-top"
									>↑ More government in personal choices</span
								>
								<span class="axis-chip axis-bottom" data-testid="map-axis-bottom"
									>↓ Less government in personal choices</span
								>
								<span class="axis-chip axis-left" data-testid="map-axis-left">
									<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="M4 12h16M14 6l6 6-6 6" />
									</svg>
									<span>Less government in the economy</span>
								</span>
								<span class="axis-chip axis-right" data-testid="map-axis-right">
									<span>More government in the economy</span>
									<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="M4 12h16M14 6l6 6-6 6" />
									</svg>
								</span>
							</div>

							{#if pinMark}
								<span
									class="pin-mono"
									aria-hidden="true"
									style="left: {(pinMark.x / svgW) * 100}%; top: {(pinMark.y / svgH) *
										100}%; transform: translate({pinMark.x > svgW * 0.78
										? '-100%'
										: '0'}, -50%) translateX({pinMark.x > svgW * 0.78 ? -20 : 20}px)">{monogram(pinMark.c.name)}</span
								>
							{/if}

							{#if active && activeMark}
								<div
									class="tip"
									class:below={tipFlipY}
									data-testid="map-tooltip"
									data-id={active.entity_id}
									bind:clientWidth={tipW}
									bind:clientHeight={tipH}
									style="left: {(activeMark.x / svgW) * 100}%; top: {(activeMark.y / svgH) *
										100}%; transform: translate({tipFlipX ? '-100%' : '0'}, {tipFlipY
										? '15%'
										: '-115%'})"
								>
									<strong class="tip-name">{displayName(active.name)}</strong>
									{#if mine.has(active.entity_id)}
										<span class="tip-mine">Makes your {mine.get(active.entity_id)?.join(', ')}</span>
									{/if}
									<span>Economy {signed(active.economy)} · choices {signed(active.choices)}</span>
									<span>{money(active.dollars_mapped ?? 0)} to {active.recipients ?? 0} lawmakers</span>
									{#if you}
										<span>{Math.round(distance(active, you))} points from you</span>
									{/if}
									<a
										class="tip-go"
										href="/e/{active.slug}"
										data-testid="map-tooltip-link"
										onpointerdown={(e) => e.stopPropagation()}>Open company page →</a
									>
								</div>
							{/if}
						</div>

						{#if clusterFocus && !picker}
							<button
								type="button"
								class="cluster-pill"
								data-testid="map-cluster-pill"
								onclick={() => (clusterFocus = null)}
							>
								<span>{clusterFocus.total} in this spot</span>
								<span class="cluster-pill-x" aria-hidden="true">×</span>
								<span class="sr-only">Clear highlight</span>
							</button>
						{/if}

						{#if picker}
							<div
								bind:this={pickerEl}
								class="tap-picker"
								data-testid="map-tap-picker"
								role="region"
								aria-label="Choose a company"
								style:left={pickerLayout ? `${pickerLayout.left}px` : undefined}
								style:top={pickerLayout ? `${pickerLayout.top}px` : undefined}
								style:max-height={pickerLayout ? `${pickerLayout.maxHeight}px` : undefined}
								style:visibility={pickerLayout && pickerLayout.maxHeight >= 48 ? 'visible' : 'hidden'}
							>
								<ul class="picker-list">
									{#each picker.items as item (item.id)}
										<li>
											<button
												type="button"
												class="picker-row"
												onclick={() => selectHit(item)}
											>
												{#if item.kind === 'you' && you}
													<span class="picker-main">
														<span class="picker-title-row">
															<span class="picker-you-dot" aria-hidden="true"></span>
															<span class="picker-name">You</span>
														</span>
														<span class="picker-sub">
															Economy {signed(you.economy)} · choices {signed(you.choices)}
														</span>
													</span>
												{:else if item.kind === 'company'}
													<span class="picker-main">
														<span class="picker-name">{displayName(item.company.name)}</span>
														<span class="picker-sub">
															Economy {signed(item.company.economy)} · choices {signed(item.company.choices)}
														</span>
													</span>
													<span class="picker-money">{money(item.company.dollars_mapped ?? 0)}</span>
												{/if}
											</button>
										</li>
									{/each}
								</ul>
								{#if picker.total > 6}
									<button type="button" class="picker-zoom-btn" onclick={zoomInFromPicker}>
										Zoom in here to see all {picker.total}
									</button>
								{/if}
							</div>
						{/if}
					</div>
				{/snippet}
			</PlotFrame>

			<div class="sr-only" aria-live="polite">{liveAnnouncement}</div>

			<!-- Docked selected company / You card (spec-v5) -->
			{#if selected?.kind === 'company' && selectedCompany}
				{@const c = selectedCompany}
				{@const isMarked = marked.has(c.entity_id)}
				<div class="sel-card" data-testid="map-company-card" bind:this={selectedCardEl}>
					<div class="sel-head">
						<div class="sel-title-wrap">
							<a href="/e/{c.slug}" class="sel-name">{displayName(c.name)}</a>
							{#if mine.has(c.entity_id)}
								<span class="sel-mine">Makes your {mine.get(c.entity_id)?.join(', ')}</span>
							{/if}
						</div>
						<button
							type="button"
							class="sel-close"
							aria-label="Close selection"
							onclick={() => (selected = null)}
						>
							<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true">
								<path d="M6 6l12 12M18 6L6 18" />
							</svg>
						</button>
					</div>
					<div class="sel-meta">
						<span>Economy {signed(c.economy)} · choices {signed(c.choices)}</span>
						<span>{money(c.dollars_mapped ?? 0)} to {c.recipients ?? 0} lawmakers</span>
						{#if you}
							<span>{Math.round(distance(c, you))} points from you</span>
						{/if}
					</div>
					<div class="sel-actions">
						<button
							type="button"
							class="sel-mark-btn"
							class:on={isMarked}
							aria-pressed={isMarked}
							onclick={() => toggleMark(c)}
						>
							<svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8">
								<circle cx="8" cy="8" r="6" /><circle cx="8" cy="8" r="2.5" fill="currentColor" />
							</svg>
							{isMarked ? 'Marked' : 'Mark'}
						</button>
						{#if selectedMark?.outside}
							<button type="button" class="sel-show-btn" onclick={showSelectedOnMap}>
								Show on map
							</button>
						{/if}
						<a href="/e/{c.slug}" class="sel-open-link">Open company →</a>
					</div>
				</div>
			{:else if selected?.kind === 'you' && you}
				<div class="sel-card sel-you-card" data-testid="map-you-card" bind:this={selectedCardEl}>
					<div class="sel-head">
						<div class="sel-you-title">
							<span class="picker-you-dot" aria-hidden="true"></span>
							<strong class="sel-name-text">You</strong>
						</div>
						<button
							type="button"
							class="sel-close"
							aria-label="Close selection"
							onclick={() => (selected = null)}
						>
							<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true">
								<path d="M6 6l12 12M18 6L6 18" />
							</svg>
						</button>
					</div>
					<div class="sel-meta">
						<span>Economy {signed(you.economy)} · choices {signed(you.choices)}</span>
					</div>
					{#if report}
						<div class="sel-actions">
							<a href="/r/{report.profileId}" class="sel-open-link">Back to your report</a>
						</div>
					{/if}
				</div>
			{/if}
		</section>

		{#if !isMobile}
			<CompanySidebar
				{companies}
				{you}
				{mine}
				{marked}
				{focusId}
				highlightId={highlighted?.entity_id ?? null}
				onHover={setActive}
				onLocate={locate}
				onToggleMark={toggleMark}
			/>
		{/if}
	</div>

	<p class="footnote">
		Only companies with a registered federal corporate PAC can appear here. Foreign-owned companies
		are barred by law from having one, and most private companies never form one, so absence from
		this map is not a statement about a company's politics.
	</p>
</main>

{#if isMobile}
	<!-- Scrim fades smoothly in sync with the bottom sheet -->
	<!-- svelte-ignore a11y_click_events_have_key_events -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="map-sheet-scrim"
		class:open={sheetExpanded}
		class:dragging={sheetDragging}
		aria-hidden="true"
		bind:this={sheetScrimEl}
		onclick={() => collapseSheet(true)}
	></div>

	<!-- Unified mobile Companies bottom sheet -->
	<div
		class="map-sheet"
		class:expanded={sheetExpanded}
		class:active={sheetActive}
		class:dragging={sheetDragging}
		role={sheetExpanded ? 'dialog' : 'region'}
		aria-modal={sheetExpanded ? 'true' : undefined}
		aria-label="Companies"
		data-testid={sheetExpanded ? 'map-sheet-expanded' : 'map-sheet-collapsed'}
		bind:this={sheetEl}
		style:--sheet-peek={`${SHEET_PEEK_BASE}px`}
		ontransitionend={onSheetTransitionEnd}
	>
		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="sheet-drag-header" onclick={onSheetHeaderClick}>
			<span class="sheet-handle" aria-hidden="true"></span>
			<div class="sheet-head-row">
				<div class="sheet-collapsed-copy">
					<span class="display" class:sheet-expanded-title={sheetExpanded} class:sheet-collapsed-title={!sheetExpanded}
						>Companies</span
					>
					<span class="sheet-collapsed-sub">
						{#if sheetExpanded}
							Tap the target to mark one on the map
						{:else}
							{data.count} companies{mineMarks.length > 0 ? ` · ${mineMarks.length} of yours` : ''}
						{/if}
					</span>
				</div>
				<button
					type="button"
					class="sheet-pill-toggle"
					bind:this={sheetToggleBtn}
					aria-label={sheetExpanded ? 'Map' : undefined}
					onclick={() => (sheetExpanded ? collapseSheet(true) : expandSheet(true))}
				>
					{sheetExpanded ? 'Map' : 'Show list'}
					<svg
						class="sheet-chevron"
						class:down={sheetExpanded}
						width="14"
						height="14"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						stroke-width="2.6"
						stroke-linecap="round"
						stroke-linejoin="round"
						aria-hidden="true"
					>
						<path d="M6 15l6-6 6 6" />
					</svg>
				</button>
			</div>
		</div>

		<div class="sheet-body" class:hidden={!sheetActive} aria-hidden={!sheetActive} inert={!sheetActive}>
			<CompanySidebar
				{companies}
				{you}
				{mine}
				{marked}
				focusId={sheetExpanded ? focusId : null}
				inSheet={true}
				highlightId={highlighted?.entity_id ?? null}
				onHover={() => {}}
				onLocate={locate}
				onToggleMark={toggleMark}
				onSelectRow={selectCompanyFromSheet}
			/>
		</div>
	</div>
{/if}

<style>
	.wrap {
		/* Standard container width (spec-v4 §6A.7, revised): the map stays the same
			 width as the rest of the site so header and footer align everywhere. */
		padding-top: 24px;
		padding-bottom: 64px;
	}

	.page-head {
		display: flex;
		flex-wrap: wrap;
		gap: 16px 24px;
		align-items: flex-start;
		justify-content: space-between;
		margin-bottom: 18px;
	}

	.eyebrow {
		font-size: 14px;
		font-weight: 700;
		letter-spacing: 0.12em;
		text-transform: uppercase;
		color: var(--orange);
	}

	.back-link {
		font-size: 13px;
		font-weight: 700;
		white-space: nowrap;
	}

	.mobile-quiz-link {
		display: none;
	}

	.highlight-note {
		display: flex;
		align-items: center;
		gap: 12px;
		font-size: 15px;
		line-height: 1.45;
		padding: 10px 14px;
		border: 1.5px solid var(--line);
		background: var(--card);
		border-radius: 10px;
		margin: 0 0 16px;
	}

	.highlight-note.muted {
		color: var(--muted);
	}

	.mono-badge {
		flex: none;
		width: 40px;
		height: 40px;
		border-radius: 10px;
		border: 2px solid var(--ink);
		background: var(--mustard);
		color: var(--ink);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		font-weight: 800;
	}

	.map-card {
		display: flex;
		flex-wrap: wrap;
		background: var(--card);
		border: 2.5px solid var(--ink);
		border-radius: 26px;
		box-shadow: 6px 6px 0 var(--mustard);
		overflow: hidden;
	}

	.plot-col {
		flex: 999 1 640px;
		min-width: 0;
		padding: 20px;
	}

	.plot-wrap {
		position: relative;
		min-width: 0;
	}

	.plot-box {
		position: relative;
		aspect-ratio: 4 / 3;
		background: var(--card);
		border: 1.5px solid var(--control);
		border-radius: 6px;
		overflow: hidden;
	}

	.plot-box:focus-visible {
		outline: 3px solid var(--orange);
		outline-offset: 2px;
	}

	.plot-box.pannable {
		cursor: grab;
		touch-action: none;
	}

	.plot-box:not(.pannable) {
		touch-action: pan-y;
	}

	.plot-box.dragging {
		cursor: grabbing;
	}

	.plot-drawing {
		display: block;
		width: 100%;
		height: 100%;
	}

	.dot {
		cursor: pointer;
		transition: fill-opacity 180ms ease;
	}

	.dot.dimmed {
		fill-opacity: 0.12;
	}

	.dot.focused {
		fill-opacity: 0.78;
	}

	.edge-dots.dimmed {
		opacity: 0.25;
	}

	.cluster-pill {
		position: absolute;
		top: 8px;
		left: 50%;
		transform: translateX(-50%);
		z-index: 15;
		min-height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		color: var(--ink);
		box-shadow: 2px 2px 0 var(--mustard);
		font-size: 13px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
		display: inline-flex;
		align-items: center;
		gap: 8px;
		white-space: nowrap;
	}

	.cluster-pill-x {
		font-size: 16px;
		line-height: 1;
		color: var(--muted);
	}

	.dot.active {
		fill: var(--orange-2);
		fill-opacity: 1;
	}

	/* A selected dot keeps its colour under the cursor, so hovering it does not read
	   as "nothing is selected here". */
	.dot.marked,
	.dot.marked.active {
		fill: var(--orange);
		fill-opacity: 1;
	}

	.lbl-leader {
		stroke: var(--ink-2);
		stroke-width: 1;
	}

	.lbl {
		font-size: 11px;
		font-weight: 600;
		fill: var(--ink);
		paint-order: stroke;
		stroke: var(--card);
		stroke-width: 3px;
		stroke-linejoin: round;
	}

	.lbl.mine {
		fill: var(--orange);
	}

	.you-text {
		font-size: 13px;
		font-weight: 800;
		fill: var(--card);
	}

	.pin-mono {
		position: absolute;
		padding: 1px 5px;
		border-radius: 6px;
		border: 1.5px solid var(--ink);
		background: var(--mustard);
		font-size: 11px;
		font-weight: 800;
		box-shadow: 2px 2px 0 var(--ink);
		pointer-events: none;
		white-space: nowrap;
	}

	.tip {
		position: absolute;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 8px 10px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		border-radius: 8px;
		font-size: 12px;
		white-space: nowrap;
		/* Readable, not clickable: a card that took the pointer blocked every dot it
		   covered. Only .tip-go opts back in. */
		pointer-events: none;
		color: var(--ink);
		z-index: 5;
	}

	.tip-name {
		font-size: 13px;
	}

	.tip-go {
		/* The one live target in the card. The padding is the hit area, and the matching
		   negative margin keeps it from growing the card. */
		pointer-events: auto;
		align-self: flex-start;
		margin: 0 -4px -4px;
		padding: 4px;
		color: var(--orange);
		font-weight: 700;
		text-decoration: none;
	}

	/* Flipped below its dot, the card's top edge is the one facing the dot, so the live
	   row moves there: the pointer reaches it without crossing the inert body. */
	.tip.below .tip-go {
		order: -1;
		margin: -4px -4px 2px;
	}

	.tip-go:hover,
	.tip-go:focus-visible {
		text-decoration: underline;
	}

	.tip-mine {
		color: var(--orange);
		font-weight: 600;
	}

	.footnote {
		margin-top: 28px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--muted);
		border-top: 1px solid var(--line);
		padding-top: 12px;
	}

	/* Mobile transient axis labels (hidden on desktop >= 900px) */
	.mobile-axis-labels {
		display: none;
	}

	/* Tap picker & docked selection card */
	.tap-picker {
		position: absolute;
		z-index: 25;
		width: min(280px, calc(100% - 16px));
		display: flex;
		flex-direction: column;
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 14px;
		box-shadow: 4px 4px 0 var(--mustard);
		overflow: hidden;
	}

	.picker-list {
		list-style: none;
		margin: 0;
		padding: 0;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior-y: contain;
	}

	.picker-list li + li {
		border-top: 1px solid var(--line-soft);
	}

	.picker-row {
		width: 100%;
		min-height: 48px;
		padding: 8px 12px;
		border: 0;
		background: transparent;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		text-align: left;
		color: var(--ink);
	}

	.picker-row:hover,
	.picker-row:active {
		background: var(--selected-soft);
	}

	.picker-main {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}

	.picker-title-row {
		display: inline-flex;
		align-items: center;
		gap: 7px;
	}

	.picker-you-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		background: var(--olive);
		box-shadow:
			0 0 0 2px var(--card),
			0 0 0 4px var(--olive);
		flex: none;
	}

	.picker-name {
		font-size: 14px;
		font-weight: 700;
		color: var(--ink);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.picker-sub {
		font-size: 12px;
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}

	.picker-money {
		flex: none;
		font-size: 12.5px;
		font-weight: 700;
		color: var(--ink-2);
		font-variant-numeric: tabular-nums;
	}

	.picker-zoom-btn {
		flex: none;
		width: 100%;
		min-height: 44px;
		padding: 0 12px;
		border: 0;
		border-top: 1.5px solid var(--line);
		background: var(--fill);
		color: var(--ink);
		font-size: 13.5px;
		font-weight: 700;
		text-align: center;
	}

	/* Docked selected company / You card */
	.sel-card {
		margin-top: 12px;
		padding: 12px 14px;
		border-radius: 14px;
		border: 1.5px solid var(--ink);
		background: var(--paper);
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.sel-head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 8px;
	}

	.sel-title-wrap {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.sel-you-title {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-height: 44px;
	}

	.sel-name {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		margin: -8px 0;
		font-size: 16px;
		font-weight: 700;
		color: var(--ink);
		align-self: flex-start;
	}

	.sel-name-text {
		font-size: 16px;
		font-weight: 700;
		color: var(--ink);
	}

	.sel-mine {
		font-size: 13px;
		font-weight: 600;
		color: var(--orange);
	}

	.sel-close {
		flex: none;
		width: 44px;
		height: 44px;
		margin: -8px -8px 0 0;
		border: 0;
		border-radius: 999px;
		background: transparent;
		color: var(--ink-2);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 0;
	}

	.sel-meta {
		display: flex;
		flex-direction: column;
		gap: 2px;
		font-size: 13px;
		color: var(--ink-2);
		font-variant-numeric: tabular-nums;
	}

	.sel-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		margin-top: 2px;
	}

	.sel-mark-btn,
	.sel-show-btn {
		min-height: 44px;
		padding: 0 14px;
		border-radius: 999px;
		border: 1.5px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 14px;
		font-weight: 600;
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.sel-mark-btn.on {
		background: var(--orange);
		border-color: var(--ink);
		color: var(--orange-ink);
	}

	.sel-open-link {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding: 0 6px;
		font-size: 14px;
		font-weight: 700;
		color: var(--orange);
		margin-left: auto;
	}

	/* Mobile company-list bottom sheet (unified persistent drawer) */
	.map-sheet-scrim {
		position: fixed;
		inset: 0;
		z-index: 105;
		background: rgba(59, 42, 30, 0.25);
		opacity: 0;
		pointer-events: none;
		transition: opacity 340ms cubic-bezier(0.32, 0.72, 0, 1);
	}

	.map-sheet-scrim.open {
		opacity: 1;
		pointer-events: auto;
	}

	.map-sheet-scrim.dragging {
		transition: none;
	}

	.map-sheet {
		position: fixed;
		left: 0;
		right: 0;
		top: 150px;
		bottom: -64px;
		z-index: 35;
		background: var(--card);
		border-top: 2px solid var(--ink);
		border-radius: 22px 22px 0 0;
		box-shadow: 0 -4px 0 var(--mustard);
		padding-top: 8px;
		padding-bottom: 64px;
		/* Exposes safe-area-inset-bottom to JS without affecting layout */
		scroll-padding-bottom: env(safe-area-inset-bottom, 0px);
		display: flex;
		flex-direction: column;
		gap: 10px;
		overflow: hidden;
		touch-action: none;
		transform: translate3d(0, calc(100% - 64px - var(--sheet-peek) - env(safe-area-inset-bottom, 0px)), 0);
		transition: transform 340ms cubic-bezier(0.32, 0.72, 0, 1);
	}

	.map-sheet.active {
		z-index: 110;
	}

	.map-sheet.expanded {
		touch-action: pan-y;
		transform: translate3d(0, 0, 0);
	}

	.map-sheet.dragging {
		transition: none;
		will-change: transform;
	}

	.sheet-handle {
		align-self: center;
		width: 40px;
		height: 5px;
		border-radius: 3px;
		background: var(--line);
	}

	.sheet-drag-header {
		flex: none;
		display: flex;
		flex-direction: column;
		gap: 6px;
		touch-action: none;
	}

	.sheet-head-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 4px 16px 0 20px;
	}

	.sheet-collapsed-copy {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.sheet-collapsed-title {
		font-size: 22px;
		letter-spacing: -0.5px;
		line-height: 1.2;
	}

	.sheet-expanded-title {
		font-size: 24px;
		letter-spacing: -0.5px;
		line-height: 1.2;
	}

	.sheet-collapsed-sub {
		font-size: 13px;
		color: var(--muted);
	}

	.sheet-pill-toggle {
		flex: none;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: 44px;
		padding: 0 14px;
		border: 0;
		border-radius: 999px;
		background: var(--fill);
		color: var(--ink);
		font-size: 14px;
		font-weight: 600;
		white-space: nowrap;
	}

	.sheet-chevron {
		transition: transform 240ms cubic-bezier(0.32, 0.72, 0, 1);
	}

	.sheet-chevron.down {
		transform: rotate(180deg);
	}

	.sheet-body {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
	}

	.sheet-body.hidden {
		visibility: hidden;
		pointer-events: none;
	}

	@media (min-width: 1100px) {
		.plot-box {
			aspect-ratio: 3 / 2;
		}
	}

	@media (max-width: 899px) {
		.map-page-main {
			padding: 0 0 calc(130px + env(safe-area-inset-bottom, 0px));
		}

		.page-head {
			padding: 14px 20px 0;
			margin-bottom: 14px;
			flex-direction: column;
			gap: 6px;
		}

		.eyebrow {
			font-size: 13px;
			font-weight: 600;
			letter-spacing: 1.2px;
		}

		.back-link,
		.mobile-quiz-link {
			display: inline-flex;
			align-items: center;
			min-height: 44px;
			font-size: 16px;
			font-weight: 700;
			color: var(--ink);
			text-decoration: underline;
			text-decoration-thickness: 2px;
			text-underline-offset: 4px;
		}

		.highlight-note {
			margin: 0 12px 12px;
		}

		.map-card {
			margin: 0 12px;
			border-width: 2px;
			border-radius: 20px;
			box-shadow: 4px 4px 0 var(--mustard);
			overflow: visible;
		}

		.plot-col {
			flex: 1 1 100%;
			padding: 14px 12px;
		}

		.plot-box {
			aspect-ratio: auto;
			height: 330px;
			border-color: var(--line);
			border-radius: 10px;
		}

		.edge-dots {
			opacity: 0.55;
		}

		.footnote {
			display: none;
		}

		/* Transient axis labels inside the plot box on mobile */
		.mobile-axis-labels {
			display: block;
			position: absolute;
			inset: 0;
			pointer-events: none;
			z-index: 2;
			opacity: 0;
			visibility: hidden;
			transition:
				opacity 150ms ease,
				visibility 0ms linear 150ms;
		}

		.mobile-axis-labels.visible {
			opacity: 1;
			visibility: visible;
			transition:
				opacity 150ms ease,
				visibility 0ms;
		}

		.axis-chip {
			position: absolute;
			padding: 2px 8px;
			border-radius: 999px;
			background: rgba(251, 244, 228, 0.94);
			border: 1px solid var(--line);
			font-size: 11.5px;
			font-weight: 700;
			color: var(--ink-2);
			white-space: nowrap;
			line-height: 1.3;
		}

		.axis-top {
			top: 6px;
			left: 50%;
			transform: translateX(-50%);
		}

		.axis-bottom {
			bottom: 6px;
			left: 50%;
			transform: translateX(-50%);
		}

		.axis-left {
			left: 6px;
			top: 50%;
			transform: translateY(-50%) rotate(180deg);
			writing-mode: vertical-rl;
			padding: 8px 2px;
			display: inline-flex;
			align-items: center;
			gap: 4px;
		}

		.axis-right {
			right: 6px;
			top: 50%;
			transform: translateY(-50%);
			writing-mode: vertical-rl;
			padding: 8px 2px;
			display: inline-flex;
			align-items: center;
			gap: 4px;
		}

		.axis-left svg,
		.axis-right svg {
			width: 11px;
			height: 11px;
			flex: none;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.mobile-axis-labels,
		.mobile-axis-labels.visible,
		.map-sheet,
		.map-sheet-scrim,
		.sheet-chevron {
			transition: none;
		}
	}
	.plot-box.hovering-dot {
		cursor: pointer;
	}
</style>
