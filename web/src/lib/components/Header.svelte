<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/stores';
	import {
		forgetSavedReport,
		renameSavedReport,
		subscribeSavedReports,
		type SavedReport
	} from '$lib/reports';
	import { lockBodyScroll, trapFocus } from '$lib/focusTrap';

	let reports = $state<SavedReport[]>([]);
	let menuOpen = $state(false);
	let mobileMenuOpen = $state(false);
	let mobileReportsOpen = $state(false);

	// One row at a time is either being renamed or asking to be removed.
	let rowMode = $state<'edit' | 'remove' | null>(null);
	let rowId = $state<string | null>(null);
	let draft = $state('');

	let menuWrap = $state<HTMLDivElement | null>(null);
	let trigger = $state<HTMLButtonElement | null>(null);
	let mobileMenuBtn = $state<HTMLButtonElement | null>(null);
	let mobileMenuEl = $state<HTMLDivElement | null>(null);
	let mobileMenuCloseBtn = $state<HTMLButtonElement | null>(null);
	let mobileSheetEl = $state<HTMLElement | null>(null);
	let mobileSheetCloseBtn = $state<HTMLButtonElement | null>(null);

	let renameInput = $state<HTMLInputElement | null>(null);
	let keepBtn = $state<HTMLButtonElement | null>(null);

	// Touch drag-to-close state for mobile Your reports bottom sheet
	let sheetTouchStartY = 0;
	let sheetDragY = $state(0);
	let sheetDragging = $state(false);

	function resetRow() {
		rowMode = null;
		rowId = null;
		draft = '';
	}

	function activeListContainer(): HTMLElement | null {
		return mobileReportsOpen ? mobileSheetEl : menuWrap;
	}

	// Closing the desktop popover always hands focus back to the button that opened it
	// (spec v3), unless the reader is following a link out of it.
	function closeMenu(returnFocus = true) {
		if (!menuOpen) return;
		menuOpen = false;
		resetRow();
		if (returnFocus) {
			tick().then(() => trigger?.focus());
		}
	}

	async function openMobileMenu() {
		mobileReportsOpen = false;
		resetRow();
		mobileMenuOpen = true;
		await tick();
		mobileMenuCloseBtn?.focus();
	}

	function closeMobileMenu(returnFocus = true) {
		if (!mobileMenuOpen) return;
		mobileMenuOpen = false;
		if (returnFocus) {
			tick().then(() => mobileMenuBtn?.focus());
		}
	}

	async function openMobileReports() {
		mobileMenuOpen = false;
		resetRow();
		sheetDragY = 0;
		mobileReportsOpen = true;
		await tick();
		mobileSheetCloseBtn?.focus();
	}

	function closeMobileReports(returnFocus = true) {
		if (!mobileReportsOpen) return;
		mobileReportsOpen = false;
		sheetDragY = 0;
		sheetDragging = false;
		resetRow();
		if (returnFocus) {
			tick().then(() => mobileMenuBtn?.focus());
		}
	}

	// Close mobile overlays on any SvelteKit navigation.
	afterNavigate(() => {
		mobileMenuOpen = false;
		mobileReportsOpen = false;
		menuOpen = false;
		resetRow();
	});

	// Focus trap and scroll lock for the mobile full-screen menu.
	$effect(() => {
		if (!mobileMenuOpen || !mobileMenuEl) return;
		const untrap = trapFocus(mobileMenuEl);
		const unlock = lockBodyScroll();
		return () => {
			untrap();
			unlock();
		};
	});

	// Focus trap and scroll lock for the mobile Your reports bottom sheet.
	$effect(() => {
		if (!mobileReportsOpen || !mobileSheetEl) return;
		const untrap = trapFocus(mobileSheetEl);
		const unlock = lockBodyScroll();
		return () => {
			untrap();
			unlock();
		};
	});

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
			if (e.key !== 'Escape') return;
			if (mobileReportsOpen) {
				e.preventDefault();
				if (rowMode) {
					const id = rowId;
					resetRow();
					tick().then(() =>
						mobileSheetEl?.querySelector<HTMLButtonElement>(`[data-row="${id}"] .row-edit`)?.focus()
					);
				} else {
					closeMobileReports(true);
				}
				return;
			}
			if (mobileMenuOpen) {
				e.preventDefault();
				closeMobileMenu(true);
				return;
			}
			if (!menuOpen) return;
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
		const mql = window.matchMedia('(min-width: 900px)');
		const onViewportChange = (ev: MediaQueryListEvent) => {
			if (ev.matches) {
				mobileMenuOpen = false;
				mobileReportsOpen = false;
				resetRow();
			} else {
				menuOpen = false;
				resetRow();
			}
		};
		mql.addEventListener('change', onViewportChange);
		document.addEventListener('click', onDocClick);
		document.addEventListener('keydown', onKey);
		return () => {
			unsub();
			mql.removeEventListener('change', onViewportChange);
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
		keepBtn?.focus();
	}

	function saveRename() {
		// An empty name keeps the old one.
		if (rowId && draft.trim()) {
			renameSavedReport(rowId, draft);
		}
		const id = rowId;
		const container = activeListContainer();
		resetRow();
		tick().then(() =>
			container?.querySelector<HTMLButtonElement>(`[data-row="${id}"] .row-edit`)?.focus()
		);
	}

	function cancelRow() {
		const id = rowId;
		const container = activeListContainer();
		resetRow();
		tick().then(() =>
			container?.querySelector<HTMLButtonElement>(`[data-row="${id}"] .row-edit`)?.focus()
		);
	}

	function confirmRemove() {
		if (!rowId) return;
		const id = rowId;
		const remaining = reports.filter((r) => r.id !== id);
		const isSheet = mobileReportsOpen;
		const container = activeListContainer();
		forgetSavedReport(id);
		resetRow();
		tick().then(() => {
			if (remaining.length === 0) {
				if (isSheet) {
					mobileSheetCloseBtn?.focus();
				} else {
					trigger?.focus();
				}
				return;
			}
			container?.querySelector<HTMLButtonElement>('.row-edit')?.focus();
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

	function onSheetTouchStart(e: TouchEvent) {
		if (e.touches.length !== 1) return;
		sheetTouchStartY = e.touches[0].clientY;
		sheetDragY = 0;
		sheetDragging = true;
	}

	function onSheetTouchMove(e: TouchEvent) {
		if (!sheetDragging || e.touches.length !== 1) return;
		const dy = e.touches[0].clientY - sheetTouchStartY;
		if (dy > 0) {
			sheetDragY = dy;
		} else {
			sheetDragY = 0;
		}
	}

	function onSheetTouchEnd() {
		if (!sheetDragging) return;
		sheetDragging = false;
		if (sheetDragY > 60) {
			closeMobileReports(true);
		} else {
			sheetDragY = 0;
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

	const onHome = $derived($page.url.pathname === '/');
	const onQuiz = $derived($page.url.pathname === '/quiz');
	const mobileMenuAriaLabel = $derived(
		reports.length === 0
			? 'Open menu'
			: reports.length === 1
				? 'Open menu, 1 saved report'
				: `Open menu, ${reports.length} saved reports`
	);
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
									<li
										class="pop-item"
										class:editing
										class:removing
										data-row={r.id}
									>
										{#if editing}
											<div class="rename-row">
												<input
													bind:this={renameInput}
													bind:value={draft}
													onkeydown={onRenameKey}
													type="text"
													aria-label="Rename report"
													maxlength="60"
													class="rename-input"
												/>
												<button type="button" class="icon-btn icon-save" aria-label="Save name" title="Save" onclick={(e) => { e.stopPropagation(); saveRename(); }}>
													<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12l5 5 9-10" /></svg>
												</button>
												<button type="button" class="icon-btn" aria-label="Cancel rename" title="Cancel" onclick={(e) => { e.stopPropagation(); cancelRow(); }}>
													<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" /></svg>
												</button>
											</div>
										{:else if removing}
											<div class="confirm-row" role="group" aria-label="Remove {r.label} from this device?">
												<div class="confirm-copy">
													<span class="confirm-title">Remove from device?</span>
													<span class="confirm-sub">Its link still works.</span>
												</div>
												<div class="confirm-actions">
													<button type="button" class="pill-btn pill-danger" onclick={(e) => { e.stopPropagation(); confirmRemove(); }}>Remove</button>
													<button type="button" class="pill-btn pill-quiet" bind:this={keepBtn} onclick={(e) => { e.stopPropagation(); cancelRow(); }}>Keep it</button>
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

		<div class="mobile-actions">
			{#if onHome}
				<a href="/quiz" class="mobile-home-cta">
					<span class="mobile-home-cta-face">Take the quiz</span>
				</a>
			{/if}
			<button
				type="button"
				class="mobile-menu-btn"
				bind:this={mobileMenuBtn}
				aria-label={mobileMenuAriaLabel}
				aria-expanded={mobileMenuOpen}
				aria-controls="mobile-menu-panel"
				onclick={openMobileMenu}
			>
				<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
					<path d="M4 7h16M4 12h16M4 17h16" />
				</svg>
				{#if reports.length > 0}
					<span class="mobile-menu-badge" aria-hidden="true" data-testid="mobile-reports-badge">{reports.length}</span>
				{/if}
			</button>
		</div>
	</div>
</header>

{#if mobileMenuOpen}
	<div
		id="mobile-menu-panel"
		class="mobile-menu-panel"
		role="dialog"
		aria-modal="true"
		aria-label="Menu"
		bind:this={mobileMenuEl}
	>
		<div class="site-header m-menu-header">
			<div class="header-inner m-menu-header-inner">
				<a href="/" class="brand" aria-label="corpoethics home" onclick={() => closeMobileMenu(false)}>
					<svg width="30" height="30" viewBox="0 0 30 30" aria-hidden="true" class="brand-sun">
						<defs>
							<clipPath id="ce-sun-menu">
								<circle cx="15" cy="15" r="13" />
							</clipPath>
						</defs>
						<circle cx="15" cy="15" r="13" fill="#E0A526" />
						<g clip-path="url(#ce-sun-menu)">
							<rect x="0" y="15" width="30" height="3.5" fill="#D2691E" />
							<rect x="0" y="20.5" width="30" height="3.5" fill="#B04E17" />
							<rect x="0" y="26" width="30" height="4" fill="#3B2A1E" />
						</g>
						<circle cx="15" cy="15" r="13" fill="none" stroke="#3B2A1E" stroke-width="2" />
					</svg>
					<span class="brand-word display">corpoethics</span>
				</a>
				<button
					type="button"
					class="m-close-btn"
					bind:this={mobileMenuCloseBtn}
					aria-label="Close menu"
					onclick={() => closeMobileMenu(true)}
				>
					<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" aria-hidden="true">
						<path d="M6 6l12 12M18 6L6 18" />
					</svg>
				</button>
			</div>
		</div>

		<nav aria-label="Mobile navigation" class="m-menu-nav">
			<button type="button" class="m-menu-row" onclick={openMobileReports}>
				<span class="m-menu-row-label">
					Your reports
					{#if reports.length > 0}
						<span class="m-row-badge" aria-hidden="true">{reports.length}</span>
					{/if}
				</span>
				<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#6e5a48" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<path d="M9 6l6 6-6 6" />
				</svg>
			</button>

			<a href="/map" class="m-menu-row" onclick={() => closeMobileMenu(false)}>
				<span class="m-menu-row-label">
					<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
						<path d="M12 3v18M3 12h18" />
						<circle cx="16.5" cy="7.5" r="1.4" fill="currentColor" stroke="none" />
						<circle cx="7.5" cy="16" r="1.4" fill="currentColor" stroke="none" />
					</svg>
					Alignment map
				</span>
				<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#6e5a48" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<path d="M9 6l6 6-6 6" />
				</svg>
			</a>

			<a href="/about" class="m-menu-row" onclick={() => closeMobileMenu(false)}>
				<span class="m-menu-row-label">How scores work</span>
				<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#6e5a48" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<path d="M9 6l6 6-6 6" />
				</svg>
			</a>

			<a href="/sources" class="m-menu-row" onclick={() => closeMobileMenu(false)}>
				<span class="m-menu-row-label">Sources</span>
				<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#6e5a48" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<path d="M9 6l6 6-6 6" />
				</svg>
			</a>
		</nav>

		<div class="m-menu-cta-wrap">
			<a href="/quiz" class="btn btn-primary btn-lg m-menu-cta" onclick={() => closeMobileMenu(false)}>
				Take the quiz
			</a>
			<p class="m-menu-note">
				<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
					<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" />
				</svg>
				No account. Your report lives at a private link.
			</p>
		</div>

		<footer class="m-menu-footer">
			<p>corpoethics is free and non-commercial. Scores come only from public records.</p>
		</footer>
	</div>
{/if}

{#if mobileReportsOpen}
	<!-- svelte-ignore a11y_click_events_have_key_events -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="sheet-scrim" aria-hidden="true" onclick={() => closeMobileReports(true)}></div>
	<div
		class="reports-sheet"
		role="dialog"
		aria-modal="true"
		aria-label="Your reports"
		bind:this={mobileSheetEl}
		style={sheetDragY > 0 ? `transform: translateY(${sheetDragY}px)` : undefined}
	>
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div
			class="sheet-drag-zone"
			ontouchstart={onSheetTouchStart}
			ontouchmove={onSheetTouchMove}
			ontouchend={onSheetTouchEnd}
			ontouchcancel={onSheetTouchEnd}
		>
			<div class="sheet-stripe" aria-hidden="true">
				<span class="sheet-stripe-mustard"></span>
				<span class="sheet-stripe-orange"></span>
			</div>
			<div class="sheet-head">
				<div class="sheet-head-copy">
					<h2 class="display sheet-title">Your reports</h2>
					<span class="sheet-sub">Saved on this device</span>
				</div>
				<button
					type="button"
					class="m-close-btn"
					bind:this={mobileSheetCloseBtn}
					aria-label="Close"
					onclick={() => closeMobileReports(true)}
				>
					<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" aria-hidden="true">
						<path d="M6 6l12 12M18 6L6 18" />
					</svg>
				</button>
			</div>
		</div>

		<div class="sheet-body">
			{#if reports.length === 0}
				<p class="sheet-empty">No reports saved on this device yet.</p>
			{:else}
				<ul class="sheet-list">
					{#each reports as r (r.id)}
						{@const editing = rowMode === 'edit' && rowId === r.id}
						{@const removing = rowMode === 'remove' && rowId === r.id}
						<li
							class="sheet-item"
							class:editing
							class:removing
							data-row={r.id}
						>
							{#if editing}
								<div class="sheet-rename-row">
									<input
										bind:this={renameInput}
										bind:value={draft}
										onkeydown={onRenameKey}
										type="text"
										aria-label="Rename report"
										maxlength="60"
										class="rename-input"
									/>
									<button type="button" class="sheet-icon-btn icon-save" aria-label="Save name" title="Save" onclick={(e) => { e.stopPropagation(); saveRename(); }}>
										<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12l5 5 9-10" /></svg>
									</button>
									<button type="button" class="sheet-icon-btn" aria-label="Cancel rename" title="Cancel" onclick={(e) => { e.stopPropagation(); cancelRow(); }}>
										<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" /></svg>
									</button>
								</div>
							{:else if removing}
								<div class="sheet-confirm-row" role="group" aria-label="Remove {r.label} from this device?">
									<div class="confirm-copy">
										<span class="confirm-title">Remove from device?</span>
										<span class="confirm-sub">Its link still works.</span>
									</div>
									<div class="confirm-actions">
										<button type="button" class="sheet-pill-btn" onclick={(e) => { e.stopPropagation(); confirmRemove(); }}>
											<span class="sheet-pill-face pill-danger">Remove</span>
										</button>
										<button type="button" class="sheet-pill-btn" bind:this={keepBtn} onclick={(e) => { e.stopPropagation(); cancelRow(); }}>
											<span class="sheet-pill-face pill-quiet">Keep it</span>
										</button>
									</div>
								</div>
							{:else}
								<div class="sheet-row">
									<a href="/r/{r.id}" class="sheet-link" onclick={() => closeMobileReports(false)}>
										<span class="sheet-label">{r.label}</span>
										<span class="sheet-meta">{[modeLabel(r.mode), dateLabel(r)].filter(Boolean).join(' · ')}</span>
									</a>
									<button type="button" class="sheet-icon-btn row-edit" aria-label="Rename {r.label}" title="Rename" onclick={(e) => startRename(e, r)}>
										<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 20h4L19 9l-4-4L4 16z" /><path d="M13.5 6.5l4 4" /></svg>
									</button>
									<button type="button" class="sheet-icon-btn icon-danger" aria-label="Remove {r.label} from this device" title="Remove from this device" onclick={(e) => askRemove(e, r)}>
										<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7h16M10 7V4h4v3M6 7l1 13h10l1-13" /></svg>
									</button>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}

			<a href="/quiz" class="sheet-new-quiz" onclick={() => closeMobileReports(false)}>
				<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
				Take a new quiz
			</a>
		</div>
	</div>
{/if}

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
		gap: 6px;
	}

	.pop-item {
		/* One fixed height for the row in normal, rename and remove states so nothing
		   in the list shifts when editing or confirming removal (spec v5). */
		height: 68px;
		box-sizing: border-box;
		border-radius: 14px;
		border: 1.5px solid transparent;
	}

	.pop-item.editing {
		background: var(--selected-soft);
		border-color: var(--ink);
	}

	.pop-item.removing {
		background: var(--selected-soft);
		border-color: var(--selected-soft);
	}

	.pop-row {
		display: flex;
		align-items: center;
		gap: 4px;
		padding: 0 4px 0 10px;
		height: 100%;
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
		gap: 1px;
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
		line-height: 1.35;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.pop-meta {
		font-size: 13px;
		color: var(--muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.icon-btn {
		width: 44px;
		height: 44px;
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

	.icon-save {
		background: var(--ink);
		color: var(--card);
	}

	.icon-save:hover {
		background: var(--orange);
		color: var(--orange-ink);
	}

	.pop-item.editing .icon-btn:not(.icon-save):hover {
		background: var(--mustard-soft);
		color: var(--ink);
	}

	.rename-row {
		display: flex;
		align-items: center;
		gap: 4px;
		padding: 0 4px 0 8px;
		height: 100%;
		box-sizing: border-box;
	}

	.rename-input {
		flex: 1;
		min-width: 0;
		height: 44px;
		padding: 0 12px;
		border-radius: 12px;
		border: 1.5px solid var(--control);
		background: var(--card);
		font-size: 15px;
		font-weight: 500;
		color: var(--ink);
		box-sizing: border-box;
	}

	.rename-input:focus {
		outline: none;
		border-color: var(--ink);
		box-shadow: 0 0 0 3px var(--mustard-soft);
	}

	.confirm-row {
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 0 8px 0 12px;
		height: 100%;
		box-sizing: border-box;
	}

	.confirm-copy {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}

	.confirm-title {
		font-size: 15px;
		font-weight: 600;
		line-height: 1.25;
		color: var(--ink);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.confirm-sub {
		font-size: 13px;
		line-height: 1.25;
		color: var(--ink-2);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.confirm-actions {
		display: flex;
		align-items: center;
		gap: 6px;
		flex: none;
	}

	.pill-btn {
		height: 40px;
		padding: 0 11px;
		border-radius: 999px;
		font-size: 14px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		white-space: nowrap;
		box-sizing: border-box;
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
		font-weight: 500;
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

	/* Mobile controls: hidden on desktop >= 900px */
	.mobile-actions {
		display: none;
	}

	/* Mobile full-screen menu & Your reports bottom sheet */
	.mobile-menu-panel {
		position: fixed;
		inset: 0;
		z-index: 120;
		background-color: var(--paper);
		background-image: radial-gradient(rgba(59, 42, 30, 0.08) 1px, transparent 1.3px);
		background-size: 7px 7px;
		display: flex;
		flex-direction: column;
		overflow-y: auto;
	}

	.m-menu-header {
		flex: none;
	}

	.m-menu-header-inner {
		min-height: 0;
		padding: 10px 10px 10px 20px;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		flex-wrap: nowrap;
	}

	.m-close-btn {
		flex: none;
		width: 44px;
		height: 44px;
		border: 0;
		border-radius: 999px;
		background: var(--fill);
		color: var(--ink);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 0;
	}

	.m-menu-nav {
		flex: 1;
		display: flex;
		flex-direction: column;
		padding: 14px 20px 0;
	}

	.m-menu-row {
		width: 100%;
		display: flex;
		align-items: center;
		justify-content: space-between;
		min-height: 58px;
		padding: 0;
		border: 0;
		border-bottom: 1.5px solid var(--line);
		background: transparent;
		text-decoration: none;
		color: var(--ink);
		text-align: left;
	}

	.m-menu-row:hover {
		color: var(--orange);
	}

	.m-menu-row-label {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 18px;
		font-weight: 500;
	}

	.m-row-badge {
		min-width: 22px;
		height: 22px;
		padding: 0 6px;
		box-sizing: border-box;
		border-radius: 999px;
		background: var(--orange);
		color: var(--orange-ink);
		font-size: 12.5px;
		font-weight: 700;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		font-variant-numeric: tabular-nums;
	}

	.m-menu-cta-wrap {
		padding: 20px 20px 0;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.m-menu-cta {
		width: 100%;
	}

	.m-menu-note {
		margin: 0;
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		font-size: 14px;
		color: var(--ink-2);
	}

	.m-menu-note svg {
		flex: none;
	}

	.m-menu-footer {
		margin-top: 24px;
		padding: 18px 20px calc(28px + env(safe-area-inset-bottom, 0px));
		border-top: 3px solid var(--ink);
		background: var(--fill);
	}

	.m-menu-footer p {
		font-size: 13px;
		line-height: 1.5;
		color: var(--ink-2);
	}

	/* Your reports bottom sheet */
	.sheet-scrim {
		position: fixed;
		inset: 0;
		z-index: 125;
		background: rgba(59, 42, 30, 0.35);
	}

	.reports-sheet {
		position: fixed;
		left: 0;
		right: 0;
		bottom: 0;
		z-index: 130;
		background: var(--card);
		border-top: 2px solid var(--ink);
		border-radius: 22px 22px 0 0;
		box-shadow: 0 -4px 0 var(--mustard);
		overflow: hidden;
		max-height: 85vh;
		display: flex;
		flex-direction: column;
	}

	.sheet-drag-zone {
		flex: none;
		touch-action: none;
	}

	.sheet-stripe {
		display: flex;
		flex-direction: column;
	}

	.sheet-stripe-mustard {
		height: 5px;
		background: var(--mustard);
	}

	.sheet-stripe-orange {
		height: 5px;
		background: var(--orange-2);
	}

	.sheet-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 10px 12px 0 20px;
	}

	.sheet-head-copy {
		display: flex;
		flex-direction: column;
	}

	.sheet-title {
		font-size: 24px;
		letter-spacing: -0.6px;
		line-height: 1.2;
	}

	.sheet-sub {
		font-size: 13px;
		color: var(--muted);
	}

	.sheet-body {
		padding: 14px 20px calc(24px + env(safe-area-inset-bottom, 0px));
		display: flex;
		flex-direction: column;
		gap: 14px;
		min-height: 0;
	}

	.sheet-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
		max-height: min(312px, 50vh);
		overflow-y: auto;
		overscroll-behavior: contain;
	}

	.sheet-empty {
		margin: 0;
		padding: 14px 0;
		font-size: 14.5px;
		color: var(--ink-2);
	}

	.sheet-item {
		height: 68px;
		flex: none;
		box-sizing: border-box;
		border-radius: 16px;
		background: var(--card);
		border: 1.5px solid var(--line);
	}

	.sheet-item.editing {
		background: var(--selected-soft);
		border-color: var(--ink);
	}

	.sheet-item.removing {
		background: var(--selected-soft);
		border-color: var(--selected-soft);
	}

	.sheet-row {
		height: 100%;
		display: flex;
		align-items: center;
		gap: 2px;
		padding: 0 6px 0 16px;
		box-sizing: border-box;
	}

	.sheet-link {
		flex: 1;
		min-width: 0;
		min-height: 44px;
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 1px;
		text-decoration: none;
		color: var(--ink);
	}

	.sheet-label {
		font-size: 15px;
		font-weight: 600;
		line-height: 1.35;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.sheet-meta {
		font-size: 13px;
		color: var(--muted);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.sheet-icon-btn {
		flex: none;
		width: 44px;
		height: 44px;
		border: 0;
		border-radius: 999px;
		background: transparent;
		color: var(--ink-2);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 0;
	}

	.sheet-icon-btn.icon-save {
		background: var(--ink);
		color: var(--card);
	}

	.sheet-rename-row {
		height: 100%;
		display: flex;
		align-items: center;
		gap: 4px;
		padding: 0 6px 0 10px;
		box-sizing: border-box;
	}

	.sheet-confirm-row {
		height: 100%;
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 0 8px 0 14px;
		box-sizing: border-box;
	}

	.sheet-pill-btn {
		flex: none;
		min-height: 44px;
		padding: 2px 0;
		border: 0;
		background: transparent;
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}

	.sheet-pill-face {
		height: 40px;
		padding: 0 10px;
		border-radius: 999px;
		font-size: 14px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		white-space: nowrap;
		box-sizing: border-box;
	}

	.sheet-new-quiz {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-height: 44px;
		font-size: 15px;
		font-weight: 600;
		color: var(--orange);
		text-decoration: none;
		align-self: flex-start;
	}

	@media (max-width: 899px) {
		.header-inner {
			min-height: 0;
			padding: 10px 10px 10px 20px;
			flex-wrap: nowrap;
			gap: 8px;
		}

		.nav {
			display: none;
		}

		.mobile-actions {
			display: flex;
			align-items: center;
			gap: 4px;
			flex: none;
		}

		.mobile-home-cta {
			display: inline-flex;
			align-items: center;
			min-height: 44px;
			text-decoration: none;
		}

		.mobile-home-cta-face {
			display: inline-flex;
			align-items: center;
			justify-content: center;
			min-height: 40px;
			padding: 0 14px;
			border-radius: 999px;
			background: var(--orange);
			color: var(--orange-ink);
			border: 2px solid var(--ink);
			box-shadow: 2px 2px 0 var(--ink);
			font-size: 14px;
			font-weight: 600;
			white-space: nowrap;
			box-sizing: border-box;
		}

		.mobile-menu-btn {
			width: 44px;
			height: 44px;
			padding: 0;
			border: 0;
			border-radius: 999px;
			background: transparent;
			color: var(--ink);
			display: inline-flex;
			align-items: center;
			justify-content: center;
			position: relative;
		}

		.mobile-menu-badge {
			position: absolute;
			top: 3px;
			right: 2px;
			min-width: 18px;
			height: 18px;
			padding: 0 4px;
			box-sizing: border-box;
			border-radius: 999px;
			background: var(--orange);
			border: 2px solid var(--paper);
			color: var(--orange-ink);
			font-size: 11px;
			font-weight: 700;
			line-height: 14px;
			text-align: center;
			font-variant-numeric: tabular-nums;
		}
	}

	@media (max-width: 380px) {
		.header-inner {
			padding-left: 14px;
			padding-right: 6px;
			gap: 6px;
		}

		.brand {
			gap: 7px;
		}

		.brand-word {
			font-size: 19px;
		}

		.mobile-home-cta-face {
			padding: 0 11px;
			font-size: 13px;
		}
	}
</style>
