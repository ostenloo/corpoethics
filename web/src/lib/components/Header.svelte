<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { page } from '$app/stores';
	import {
		forgetSavedReport,
		renameSavedReport,
		subscribeSavedReports,
		type SavedReport
	} from '$lib/reports';

	let reports = $state<SavedReport[]>([]);
	let menuOpen = $state(false);
	// One row at a time is either being renamed or asking to be removed.
	let rowMode = $state<'edit' | 'remove' | null>(null);
	let rowId = $state<string | null>(null);
	let draft = $state('');
	let menuWrap = $state<HTMLDivElement | null>(null);
	let trigger = $state<HTMLButtonElement | null>(null);
	let renameInput = $state<HTMLInputElement | null>(null);
	let removeBtn = $state<HTMLButtonElement | null>(null);

	function resetRow() {
		rowMode = null;
		rowId = null;
		draft = '';
	}

	// Closing the popover always hands focus back to the button that opened it
	// (spec v3), unless the reader is following a link out of it.
	function closeMenu(returnFocus = true) {
		if (!menuOpen) return;
		menuOpen = false;
		resetRow();
		if (returnFocus) {
			tick().then(() => trigger?.focus());
		}
	}

	onMount(() => {
		const unsub = subscribeSavedReports((list) => {
			reports = list;
			if (list.length === 0 && menuOpen) {
				menuOpen = false;
				resetRow();
			}
		});
		const onDocClick = (e: MouseEvent) => {
			if (!menuOpen || !menuWrap) return;
			const path = typeof e.composedPath === 'function' ? e.composedPath() : [];
			if (path.includes(menuWrap) || menuWrap.contains(e.target as Node)) return;
			// A click elsewhere on the page moves focus there; don't steal it back.
			closeMenu(false);
		};
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== 'Escape' || !menuOpen) return;
			if (rowMode) {
				const id = rowId;
				resetRow();
				// Back to the row's action buttons so keyboard users don't lose their place.
				tick().then(() =>
					menuWrap?.querySelector<HTMLButtonElement>(`[data-row="${id}"] .row-edit`)?.focus()
				);
			} else {
				closeMenu(true);
			}
		};
		document.addEventListener('click', onDocClick);
		document.addEventListener('keydown', onKey);
		return () => {
			unsub();
			document.removeEventListener('click', onDocClick);
			document.removeEventListener('keydown', onKey);
		};
	});

	function toggleMenu() {
		if (menuOpen) {
			closeMenu(true);
		} else {
			menuOpen = true;
			resetRow();
		}
	}

	async function startRename(e: MouseEvent, r: SavedReport) {
		e.stopPropagation();
		rowMode = 'edit';
		rowId = r.id;
		draft = r.label;
		await tick();
		renameInput?.focus();
		renameInput?.select();
	}

	async function askRemove(e: MouseEvent, r: SavedReport) {
		e.stopPropagation();
		rowMode = 'remove';
		rowId = r.id;
		await tick();
		removeBtn?.focus();
	}

	function saveRename() {
		// An empty name keeps the old one.
		if (rowId && draft.trim()) {
			renameSavedReport(rowId, draft);
		}
		const id = rowId;
		resetRow();
		tick().then(() =>
			menuWrap?.querySelector<HTMLButtonElement>(`[data-row="${id}"] .row-edit`)?.focus()
		);
	}

	function cancelRow() {
		const id = rowId;
		resetRow();
		tick().then(() =>
			menuWrap?.querySelector<HTMLButtonElement>(`[data-row="${id}"] .row-edit`)?.focus()
		);
	}

	function confirmRemove() {
		if (!rowId) return;
		const id = rowId;
		const remaining = reports.filter((r) => r.id !== id);
		forgetSavedReport(id);
		resetRow();
		tick().then(() => {
			if (remaining.length === 0) {
				trigger?.focus();
				return;
			}
			menuWrap?.querySelector<HTMLButtonElement>('.row-edit')?.focus();
		});
	}

	function onRenameKey(e: KeyboardEvent) {
		if (e.key === 'Enter') {
			e.preventDefault();
			saveRename();
		} else if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			cancelRow();
		}
	}

	function modeLabel(m: string): string {
		if (m === 'both') return 'Values and Politics';
		if (m === 'politics') return 'Politics';
		return 'Values';
	}

	function dateLabel(r: SavedReport): string {
		const iso = r.updated_at || r.created_at;
		if (!iso) return '';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return '';
		const now = new Date();
		const sameDay = d.toDateString() === now.toDateString();
		const edited = r.updated_at && r.created_at && r.updated_at !== r.created_at;
		if (sameDay) return edited ? 'Edited today' : 'Today';
		const label = d.toLocaleDateString('en-US', {
			month: 'short',
			day: 'numeric',
			...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' } : {})
		});
		return edited ? `Edited ${label}` : label;
	}

	const onQuiz = $derived($page.url.pathname === '/quiz');
</script>

<header class="site-header">
	<div class="wrap header-inner">
		<a href="/" class="brand" aria-label="corpoethics home">
			<svg width="30" height="30" viewBox="0 0 30 30" aria-hidden="true" class="brand-sun">
				<defs>
					<clipPath id="ce-sun-hdr">
						<circle cx="15" cy="15" r="13" />
					</clipPath>
				</defs>
				<circle cx="15" cy="15" r="13" fill="#E0A526" />
				<g clip-path="url(#ce-sun-hdr)">
					<rect x="0" y="15" width="30" height="3.5" fill="#D2691E" />
					<rect x="0" y="20.5" width="30" height="3.5" fill="#B04E17" />
					<rect x="0" y="26" width="30" height="4" fill="#3B2A1E" />
				</g>
				<circle cx="15" cy="15" r="13" fill="none" stroke="#3B2A1E" stroke-width="2" />
			</svg>
			<span class="brand-word display">corpoethics</span>
		</a>

		<nav aria-label="Primary" class="nav">
			{#if reports.length > 0}
				<div class="reports-menu" bind:this={menuWrap}>
					<button
						type="button"
						class="reports-trigger"
						class:open={menuOpen}
						bind:this={trigger}
						aria-expanded={menuOpen}
						aria-haspopup="true"
						aria-controls="your-reports-popover"
						onclick={toggleMenu}
					>
						Your reports
						<span class="count-badge" aria-label="{reports.length} saved">{reports.length}</span>
						<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d={menuOpen ? 'M6 15l6-6 6 6' : 'M6 9l6 6 6-6'} />
						</svg>
					</button>

					{#if menuOpen}
						<div id="your-reports-popover" class="reports-popover" role="dialog" aria-label="Your reports">
							<div class="pop-stripe" aria-hidden="true"></div>
							<div class="pop-head">
								<span class="pop-title display">Your reports</span>
								<span class="pop-sub">Saved on this device</span>
							</div>
							<ul class="pop-list">
								{#each reports as r (r.id)}
									{@const editing = rowMode === 'edit' && rowId === r.id}
									{@const removing = rowMode === 'remove' && rowId === r.id}
									<li class="pop-item" class:active={editing || removing} data-row={r.id}>
										{#if editing}
											<div class="rename-row">
												<input
													bind:this={renameInput}
													bind:value={draft}
													onkeydown={onRenameKey}
													type="text"
													aria-label="Report name"
													maxlength="60"
													class="rename-input"
												/>
												<button type="button" class="icon-btn icon-ok" aria-label="Save name" title="Save" onclick={(e) => { e.stopPropagation(); saveRename(); }}>
													<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5" /></svg>
												</button>
												<button type="button" class="icon-btn" aria-label="Cancel rename" title="Cancel" onclick={(e) => { e.stopPropagation(); cancelRow(); }}>
													<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" /></svg>
												</button>
											</div>
										{:else if removing}
											<div class="confirm-row" role="group" aria-label="Confirm removal">
												<p class="confirm-text">
													Remove <strong>{r.label}</strong> from this device? Anyone with its link can still open it.
												</p>
												<div class="confirm-actions">
													<button type="button" class="pill-btn pill-danger" bind:this={removeBtn} onclick={(e) => { e.stopPropagation(); confirmRemove(); }}>Remove</button>
													<button type="button" class="pill-btn pill-quiet" onclick={(e) => { e.stopPropagation(); cancelRow(); }}>Keep it</button>
												</div>
											</div>
										{:else}
											<div class="pop-row">
												<a href="/r/{r.id}" class="pop-link" onclick={() => closeMenu(false)}>
													<span class="pop-label">{r.label}</span>
													<span class="pop-meta">{[modeLabel(r.mode), dateLabel(r)].filter(Boolean).join(' · ')}</span>
												</a>
												<button type="button" class="icon-btn row-edit" aria-label="Rename {r.label}" title="Rename" onclick={(e) => startRename(e, r)}>
													<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 20h4L19 9l-4-4L4 16v4z" /><path d="M13.5 6.5l4 4" /></svg>
												</button>
												<button type="button" class="icon-btn icon-danger" aria-label="Remove {r.label} from this device" title="Remove from this device" onclick={(e) => askRemove(e, r)}>
													<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13" /></svg>
												</button>
											</div>
										{/if}
									</li>
								{/each}
							</ul>
							<a href="/quiz" class="new-quiz" onclick={() => closeMenu(false)}>
								<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
								Take a new quiz
							</a>
						</div>
					{/if}
				</div>
			{/if}

			<a href="/map" class="nav-link" class:active={$page.url.pathname === '/map'}>
				<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
					<path d="M12 3v18M3 12h18" />
					<circle cx="16.5" cy="8" r="2.2" fill="currentColor" stroke="none" />
					<circle cx="7.5" cy="15.5" r="1.6" fill="currentColor" stroke="none" />
				</svg>
				Alignment map
			</a>
			<a href="/about" class="nav-link" class:active={$page.url.pathname === '/about'}>
				How scores work
			</a>
			<a href="/sources" class="nav-link" class:active={$page.url.pathname === '/sources'}>
				Sources
			</a>
			{#if !onQuiz}
				<a href="/quiz" class="btn btn-primary quiz-cta">Take the quiz</a>
			{/if}
		</nav>
	</div>
</header>

<style>
	.site-header {
		border-bottom: 3px solid var(--ink);
		box-shadow:
			0 6px 0 var(--mustard),
			0 12px 0 var(--orange-2);
		margin-bottom: 12px;
		background: var(--paper);
		position: relative;
		z-index: 40;
	}

	.header-inner {
		min-height: 68px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding-top: 8px;
		padding-bottom: 8px;
	}

	.brand {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		text-decoration: none;
		color: var(--ink);
		min-height: 44px;
	}

	.brand:hover {
		color: var(--ink);
	}

	.brand-sun {
		flex: none;
	}

	.brand-word {
		font-size: 21px;
		line-height: 1;
	}

	.nav {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}

	.nav-link {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		min-height: 44px;
		padding: 0 11px;
		font-size: 14px;
		font-weight: 500;
		color: var(--muted);
		text-decoration: none;
		background: transparent;
		border: none;
		border-radius: 999px;
	}

	.nav-link:hover,
	.nav-link.active {
		color: var(--ink);
		background: var(--fill);
	}

	.reports-menu {
		position: relative;
	}

	.reports-trigger {
		height: 44px;
		padding: 0 12px;
		border-radius: 999px;
		border: 2px solid transparent;
		background: transparent;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 14px;
		font-weight: 600;
		color: var(--ink);
	}

	.reports-trigger:hover {
		background: var(--fill);
	}

	.reports-trigger.open {
		border-color: var(--ink);
		background: var(--card);
	}

	.count-badge {
		min-width: 22px;
		height: 22px;
		padding: 0 6px;
		border-radius: 999px;
		background: var(--orange);
		color: var(--orange-ink);
		font-size: 12px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		font-variant-numeric: tabular-nums;
	}

	.reports-popover {
		position: absolute;
		right: 0;
		top: calc(100% + 10px);
		width: min(380px, calc(100vw - 32px));
		background: var(--card);
		border: 2px solid var(--ink);
		border-radius: 18px;
		box-shadow: 6px 6px 0 var(--ink);
		overflow: hidden;
		z-index: 80;
	}

	.pop-stripe {
		height: 9px;
		background: linear-gradient(var(--mustard) 0 33%, var(--orange-2) 33% 66%, var(--orange) 66%);
	}

	.pop-head {
		padding: 14px 16px 10px;
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
	}

	.pop-title {
		font-size: 20px;
	}

	.pop-sub {
		font-size: 12px;
		color: var(--muted);
	}

	.pop-list {
		list-style: none;
		margin: 0;
		padding: 0 8px 8px;
		max-height: 360px;
		overflow-y: auto;
		overscroll-behavior: contain;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.pop-item {
		/* One height for the row in every state. 64px clears the link row's natural
		   62.5px (two lines of text) with a little slack, so renaming cannot make the
		   menu jump. */
		--pop-row-h: 64px;
		border-radius: 12px;
	}

	.pop-item.active {
		background: var(--selected-soft);
	}

	.pop-row {
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 6px 6px 6px 10px;
		min-height: var(--pop-row-h);
		box-sizing: border-box;
		border-radius: 12px;
	}

	.pop-row:hover {
		background: var(--paper);
	}

	.pop-link {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 4px 0;
		text-decoration: none;
		color: var(--ink);
	}

	.pop-link:hover {
		color: var(--ink);
	}

	.pop-link:hover .pop-label {
		color: var(--orange);
	}

	.pop-label {
		font-size: 15px;
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.pop-meta {
		font-size: 12px;
		color: var(--muted);
	}

	.icon-btn {
		width: 36px;
		height: 36px;
		flex: none;
		border-radius: 50%;
		border: none;
		background: transparent;
		color: var(--ink-2);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 0;
		cursor: pointer;
	}

	.icon-btn:hover {
		background: var(--selected-soft);
		color: var(--ink);
	}

	.icon-danger:hover {
		background: var(--rust-soft);
		color: var(--rust);
	}

	.icon-ok:hover {
		background: var(--olive-soft);
		color: var(--olive-ink);
	}

	/* The rename and confirm rows sit on an --selected-soft row, where the default
	   icon hover paints that very tint and so reads as no hover at all. Step it up
	   a shade there, and restate the check's olive so it wins on specificity. */
	.pop-item.active .icon-btn:hover {
		background: var(--mustard-soft);
		color: var(--ink);
	}

	.pop-item.active .icon-ok:hover {
		background: var(--olive-soft);
		color: var(--olive-ink);
	}

	/* Renaming swaps into the row in place, so it carries the same padding and the
	   same min-height: the menu must not jump when the pencil is clicked. */
	.rename-row {
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 6px 6px 6px 10px;
		min-height: var(--pop-row-h);
		box-sizing: border-box;
	}

	.rename-input {
		flex: 1;
		min-width: 0;
		height: 36px;
		padding: 0 10px;
		border-radius: 10px;
		border: 1.5px solid var(--control);
		background: var(--card);
		font-size: 15px;
		font-weight: 600;
		color: var(--ink);
	}

	.rename-input:focus {
		outline: none;
		border-color: var(--ink);
		box-shadow: 0 0 0 3px var(--mustard-soft);
	}

	.confirm-row {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px 12px;
	}

	.confirm-text {
		font-size: 14px;
		line-height: 1.4;
		overflow-wrap: anywhere;
	}

	.confirm-actions {
		display: flex;
		gap: 8px;
	}

	.pill-btn {
		height: 36px;
		padding: 0 14px;
		border-radius: 999px;
		font-size: 13px;
	}

	.pill-danger {
		border: 2px solid var(--ink);
		background: var(--rust);
		color: var(--orange-ink);
		font-weight: 600;
	}

	.pill-quiet {
		border: 1.5px solid var(--control);
		background: transparent;
		color: var(--ink);
	}

	.new-quiz {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 48px;
		padding: 0 18px;
		border-top: 1.5px solid var(--line);
		font-size: 14px;
		font-weight: 600;
		text-decoration: none;
		color: var(--orange);
	}

	.new-quiz:hover {
		background: var(--paper);
		color: var(--orange);
	}

	.quiz-cta {
		height: 44px;
		padding: 0 16px;
		font-size: 14px;
	}
</style>
