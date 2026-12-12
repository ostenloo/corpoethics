<script lang="ts">
	import type { PageData } from './$types';
	import PlotFrame from '$lib/map/PlotFrame.svelte';
	import CompanySidebar from '$lib/map/CompanySidebar.svelte';
	import ReportBanner from '$lib/map/ReportBanner.svelte';
	import { attachGestures } from '$lib/map/gestures';
	import type { MapCompany, View } from '$lib/map/model';
	import {
		FIT_VIEW,
		ZOOM_STEP,
		centreOn,
		clampView,
		displayName,
		distance,
		dotDiameter,
		fitBounds,
		maxZoomFor,
		monogram,
		placeLabels,
		panPixels,
		signed,
		ticks,
		viewBounds,
		zeroPos,
		zoomAt
	} from '$lib/map/model';

	let { data }: { data: PageData } = $props();

	// The plot is one SVG in these units rather than ~455 positioned nodes, so a pan
	// moves one viewBox instead of rewriting 455 inline styles each frame.
	const VW = 900;
	const VH = 600;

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
	const canPan = $derived(view.zoom < 0.999);

	let plotEl = $state<HTMLElement | null>(null);
	let dragging = $state(false);
	let activeId = $state<string | null>(null);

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
	function sx(x: number): number {
		return ((x - bounds.x0) / (bounds.x1 - bounds.x0)) * VW;
	}
	function sy(y: number): number {
		return ((bounds.y1 - y) / (bounds.y1 - bounds.y0)) * VH;
	}
	const clampX = (v: number) => Math.max(6, Math.min(VW - 6, v));
	const clampY = (v: number) => Math.max(6, Math.min(VH - 6, v));

	const maxDollars = $derived(Math.max(1, ...companies.map((c) => c.dollars_mapped ?? 0)));

	interface Mark {
		c: MapCompany;
		x: number;
		y: number;
		r: number;
		outside: boolean;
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
				r: dotDiameter(c.dollars_mapped ?? 0, maxDollars) / 2,
				outside: rawX < 0 || rawX > VW || rawY < 0 || rawY > VH,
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
			outside: rawX < 0 || rawX > VW || rawY < 0 || rawY > VH
		};
	});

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

	// Labels, in spec-v4 §6A.2 priority: the reader's own companies first, then the
	// field companies by dollars. Field labels are capped (7, or 12 with a report);
	// the reader's own companies are always attempted. Hidden while dragging so they
	// do not strobe.
	const labels = $derived.by(() => {
		if (dragging) return [];
		// Re-run when the view settles, not on every intermediate view.
		settled;
		const byDollars = (a: Mark, b: Mark) => (b.c.dollars_mapped ?? 0) - (a.c.dollars_mapped ?? 0);
		const mine = mineMarks.filter((m) => !m.outside).sort(byDollars);
		const field = fieldMarks.filter((m) => !m.outside).sort(byDollars);
		const items = [...mine, ...field].map((m) => ({
			id: m.c.entity_id,
			text: displayName(m.c.name),
			x: m.x,
			y: m.y,
			r: m.r,
			mine: m.isMine
		}));
		// Only the fixed marks: placeLabels blocks each dot as it passes over it.
		const protect: { x: number; y: number; r: number }[] = [];
		if (youPt) protect.push({ x: youPt.x, y: youPt.y, r: 22 });
		if (pinMark) protect.push({ x: pinMark.x, y: pinMark.y, r: pinMark.r + 8 });
		return placeLabels(items, protect, VW, VH, mine.length > 0 ? 12 : 7);
	});

	const active = $derived(
		activeId ? (companies.find((c) => c.entity_id === activeId) ?? null) : null
	);
	const activeMark = $derived(
		activeId ? (marks.find((m) => m.c.entity_id === activeId) ?? null) : null
	);

	// ── controls ────────────────────────────────────────────────────────────
	function setView(v: View) {
		view = clampView(fit, v, maxZoom);
	}
	function zoomStep(factor: number) {
		setView(zoomAt(fit, view, factor, 0.5, 0.5, maxZoom));
	}
	function doFit() {
		view = { ...FIT_VIEW };
	}
	function locate(c: MapCompany) {
		activeId = c.entity_id;
		const inX = c.economy >= bounds.x0 && c.economy <= bounds.x1;
		const inY = c.choices >= bounds.y0 && c.choices <= bounds.y1;
		if (!inX || !inY) setView(centreOn(fit, view, c.economy, c.choices, maxZoom));
	}

	$effect(() => {
		const el = plotEl;
		if (!el) return;
		return attachGestures(el, {
			canPan: () => canPan,
			panBy: (dx, dy) => {
				const r = el.getBoundingClientRect();
				setView(panPixels(fit, view, dx, dy, r.width, r.height, maxZoom));
			},
			zoomAt: (f, fx, fy) => setView(zoomAt(fit, view, f, fx, fy, maxZoom)),
			zoomStep,
			fit: doFit,
			onDragChange: (d) => (dragging = d)
		});
	});

	function onPlotHover(e: MouseEvent | FocusEvent) {
		if (dragging) return;
		const el = (e.target as Element | null)?.closest('[data-id]');
		activeId = el instanceof SVGElement || el instanceof HTMLElement ? (el.dataset.id ?? null) : null;
	}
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

<main class="wrap" id="main-content">
	<div class="page-head">
		<div>
			<div class="eyebrow">Alignment map · {data.count} companies</div>
			<h1 class="display page-h1">
				{report
					? 'Where you and the companies with PAC money stand'
					: 'Where the companies with PAC money stand'}
			</h1>
			<p class="lead">
				A company's dot comes from how the lawmakers its PAC funds voted on the same questions you
				answered, weighted by how much money each one got. It is not a party label, and a company
				near you is one whose PAC money went to lawmakers who voted the way you answered, not one
				that necessarily shares your views.
			</p>
		</div>
		{#if !report}
			<a href="/quiz" class="quiz-cta">Take the quiz to add your dot →</a>
		{/if}
	</div>

	<ReportBanner {report} status={data.reportStatus} />

	{#if highlighted}
		<div class="highlight-note" data-testid="map-highlight">
			<span class="mono-badge" aria-hidden="true">{monogram(highlighted.name)}</span>
			<span>
				Showing <strong>{displayName(highlighted.name)}</strong> among all {data.count} placed
				companies — it's the ringed dot. Economy
				<strong>{signed(highlighted.economy)}</strong>, personal choices
				<strong>{signed(highlighted.choices)}</strong>.
			</span>
		</div>
	{:else if data.highlight}
		<div class="highlight-note muted" data-testid="map-highlight-missing">
			That company has no federal corporate PAC giving on record, so it cannot be placed. The full
			map is below.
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
				onZoomIn={() => zoomStep(ZOOM_STEP)}
				onZoomOut={() => zoomStep(1 / ZOOM_STEP)}
				onFit={doFit}
			>
				{#snippet plot()}
					<!-- The plot is a focusable map widget: role=application with tabindex is
					     the intended pattern for arrow-key panning, and the sidebar remains
					     the full keyboard route to every company. -->
					<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<div
						class="plot-box"
						class:pannable={canPan}
						class:dragging
						bind:this={plotEl}
						data-testid="public-alignment-plot"
						data-x0={bounds.x0.toFixed(2)}
						data-x1={bounds.x1.toFixed(2)}
						tabindex="0"
						role="application"
						aria-roledescription="map"
						aria-label="Alignment map of {data.count} companies. Arrow keys pan when zoomed in, plus and minus zoom, 0 fits. The company list beside the plot names every one."
						onmouseover={onPlotHover}
						onmouseout={() => (activeId = null)}
						onfocusin={onPlotHover}
						onfocusout={() => (activeId = null)}
					>
						<svg viewBox="0 0 {VW} {VH}" preserveAspectRatio="none" aria-hidden="true">
							<g stroke="var(--line-soft)" stroke-width="1" vector-effect="non-scaling-stroke">
								{#each xTicks as t (t.v)}
									{#if !t.zero}<line x1={sx(t.v)} y1="0" x2={sx(t.v)} y2={VH} />{/if}
								{/each}
								{#each yTicks as t (t.v)}
									{#if !t.zero}<line x1="0" y1={sy(t.v)} x2={VW} y2={sy(t.v)} />{/if}
								{/each}
							</g>

							<!-- True zero, drawn at exactly 0 rather than at whichever tick is nearest. -->
							<g stroke="var(--control)" stroke-width="2" vector-effect="non-scaling-stroke">
								{#if zeroX !== null}
									<line x1={(zeroX / 100) * VW} y1="0" x2={(zeroX / 100) * VW} y2={VH} />
								{/if}
								{#if zeroY !== null}
									<line x1="0" y1={VH - (zeroY / 100) * VH} x2={VW} y2={VH - (zeroY / 100) * VH} />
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
										/>
									{/if}
								{/each}
							</g>

							<!-- Outside the window: hollow, pinned to the edge rather than dropped. -->
							<g fill="none" stroke="var(--control)" stroke-width="1.5" vector-effect="non-scaling-stroke">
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

							{#each markedMarks as m (m.c.entity_id + '-mk')}
								<circle
									cx={m.x}
									cy={m.y}
									r={m.r + 4}
									fill="none"
									stroke="var(--ink-2)"
									stroke-width="1.5"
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

							{#if youPt}
								<g class="you" data-testid="map-dot-you">
									<circle cx={youPt.x} cy={youPt.y} r="13" fill="none" stroke="var(--olive)" stroke-width="2.5" vector-effect="non-scaling-stroke" opacity={youPt.outside ? 0.7 : 1} />
									<circle cx={youPt.x} cy={youPt.y} r="7" fill="var(--olive)" opacity={youPt.outside ? 0.7 : 1} />
									<rect x={youPt.x + 18} y={youPt.y - 11} width="42" height="22" rx="11" fill="var(--olive)" />
									<text x={youPt.x + 27} y={youPt.y + 5} class="you-text">You</text>
								</g>
							{/if}
						</svg>

						{#if pinMark}
							<span
								class="pin-mono"
								aria-hidden="true"
								style="left: {(pinMark.x / VW) * 100}%; top: {(pinMark.y / VH) *
									100}%; transform: translate({pinMark.x > VW * 0.78
									? '-100%'
									: '0'}, -50%) translateX({pinMark.x > VW * 0.78 ? -20 : 20}px)">{monogram(pinMark.c.name)}</span
							>
						{/if}

						{#if active && activeMark}
							<div
								class="tip"
								data-testid="map-tooltip"
								style="left: {(activeMark.x / VW) * 100}%; top: {(activeMark.y / VH) *
									100}%; transform: translate({activeMark.x > VW * 0.6 ? '-100%' : '0'}, -115%)"
							>
								<strong>{displayName(active.name)}</strong>
								{#if mine.has(active.entity_id)}
									<span class="tip-mine">Makes your {mine.get(active.entity_id)?.join(', ')}</span>
								{/if}
								<span>Economy {signed(active.economy)} · choices {signed(active.choices)}</span>
								{#if you}
									<span>{Math.round(distance(active, you))} points from you</span>
								{/if}
							</div>
						{/if}
					</div>
				{/snippet}
			</PlotFrame>
		</section>

		<CompanySidebar
			{companies}
			{you}
			{mine}
			{marked}
			highlightId={highlighted?.entity_id ?? null}
			onHover={(id) => (activeId = id)}
			onLocate={locate}
			onToggleMark={toggleMark}
		/>
	</div>

	<p class="footnote">
		Only companies with a registered federal corporate PAC can appear here. Foreign-owned companies
		are barred by law from having one, and most private companies never form one, so absence from
		this map is not a statement about a company's politics.
	</p>
</main>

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
		margin-bottom: 10px;
	}

	.page-h1 {
		font-size: 40px;
		line-height: 1.1;
		margin: 0 0 10px;
	}

	.lead {
		font-size: 16px;
		line-height: 1.5;
		margin: 0;
		max-width: 72ch;
	}

	.quiz-cta {
		flex: none;
		padding: 10px 18px;
		border-radius: 999px;
		border: 2px solid var(--ink);
		background: var(--orange);
		color: var(--orange-ink);
		box-shadow: 2px 2px 0 var(--ink);
		font-weight: 700;
		font-size: 14px;
		text-decoration: none;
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

	.plot-box svg {
		display: block;
		width: 100%;
		height: 100%;
	}

	.dot.active {
		fill: var(--orange-2);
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
		pointer-events: none;
		z-index: 5;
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

	@media (min-width: 1100px) {
		.plot-box {
			aspect-ratio: 3 / 2;
		}
	}

	@media (max-width: 640px) {
		.page-h1 {
			font-size: 28px;
		}
		.lbl:not(.mine) {
			display: none;
		}
	}
</style>
