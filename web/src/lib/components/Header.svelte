<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { page } from '$app/stores';
	import {
		forgetSavedReport,
		renameSavedReport,
		subscribeSavedReports,
		type SavedReport
	} from '$lib/reports';
	import ConfirmModal from '$lib/components/ConfirmModal.svelte';

	let reports = $state<SavedReport[]>([]);
	let menuOpen = $state(false);
	let editingId = $state<string | null>(null);
	let editingLabel = $state('');
	let menuWrap = $state<HTMLDivElement | null>(null);
	let renameInput = $state<HTMLInputElement | null>(null);
	let pendingForget = $state<SavedReport | null>(null);

	onMount(() => {
		const unsub = subscribeSavedReports((list) => {
			reports = list;
		});
		const onDocClick = (e: MouseEvent) => {
			if (!menuOpen || !menuWrap) return;
			const path = typeof e.composedPath === 'function' ? e.composedPath() : [];
			if (path.includes(menuWrap) || menuWrap.contains(e.target as Node)) return;
			menuOpen = false;
			editingId = null;
		};
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape' && menuOpen) {
				if (editingId) {
					editingId = null;
				} else {
					menuOpen = false;
				}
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

	async function startRename(e: MouseEvent, r: SavedReport) {
		e.stopPropagation();
		editingId = r.id;
		editingLabel = r.label;
		await tick();
		renameInput?.focus();
		renameInput?.select();
	}

	function commitRename(id: string) {
		if (editingLabel.trim()) {
			renameSavedReport(id, editingLabel);
		}
		editingId = null;
	}

	function handleForget(e: MouseEvent, r: SavedReport) {
		e.stopPropagation();
		pendingForget = r;
	}

	function confirmForget() {
		if (pendingForget) {
			forgetSavedReport(pendingForget.id);
			pendingForget = null;
		}
	}

	function modeBadge(m: string): string {
		if (m === 'both') return 'Values + Politics';
		if (m === 'politics') return 'Politics';
		return 'Values';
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
						class="nav-link reports-trigger"
						aria-expanded={menuOpen}
						aria-haspopup="true"
						onclick={() => {
							menuOpen = !menuOpen;
							editingId = null;
						}}
					>
						Your reports ({reports.length})
						<svg
							width="14"
							height="14"
							viewBox="0 0 24 24"
							fill="none"
							stroke="currentColor"
							stroke-width="2.4"
							stroke-linecap="round"
							stroke-linejoin="round"
							aria-hidden="true"
						>
							<path d="M6 9l6 6 6-6" />
						</svg>
					</button>

					{#if menuOpen}
						<div
							class="reports-popover card-ink-shadow"
							role="region"
							aria-label="Saved reports on this device"
						>
							<div class="pop-head">
								<span class="eyebrow-muted">Saved on this device</span>
							</div>
							<ul class="pop-list">
								{#each reports as r (r.id)}
									<li class="pop-item">
										{#if editingId === r.id}
											<form
												class="rename-form"
												onsubmit={(e) => {
													e.preventDefault();
													commitRename(r.id);
												}}
											>
												<input
													bind:this={renameInput}
													type="text"
													bind:value={editingLabel}
													aria-label="Report label"
													maxlength="60"
													class="rename-input"
												/>
												<button type="submit" class="save-btn">Save</button>
												<button
													type="button"
													class="icon-btn"
													aria-label="Cancel rename"
													title="Cancel"
													onclick={(e) => {
														e.stopPropagation();
														editingId = null;
													}}
												>
													<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
														<path d="M6 6l12 12M18 6L6 18" />
													</svg>
												</button>
											</form>
										{:else}
											<div class="pop-row">
												<a
													href="/r/{r.id}"
													class="pop-link"
													onclick={() => (menuOpen = false)}
												>
													<span class="pop-label">{r.label}</span>
													<span class="pop-meta">{modeBadge(r.mode)}</span>
												</a>
												<div class="pop-actions">
													<button
														type="button"
														class="icon-btn"
														aria-label="Rename {r.label}"
														title="Rename"
														onclick={(e) => startRename(e, r)}
													>
														<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
															<path d="M12 20h9" />
															<path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4 12.5-12.5z" />
														</svg>
													</button>
													<button
														type="button"
														class="icon-btn icon-danger"
														aria-label="Forget {r.label} from this device"
														title="Forget from this device"
														onclick={(e) => handleForget(e, r)}
													>
														<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
															<path d="M3 6h18" />
															<path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2" />
															<path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
															<path d="M10 11v6M14 11v6" />
														</svg>
													</button>
												</div>
											</div>
										{/if}
									</li>
								{/each}
							</ul>
						</div>
					{/if}
				</div>
			{/if}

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

<ConfirmModal
	open={pendingForget !== null}
	title="Remove from this device?"
	message={pendingForget
		? `Remove “${pendingForget.label}” from Your reports on this browser? You won’t be able to edit it from here unless you saved your private edit link.`
		: ''}
	confirmLabel="Remove"
	onConfirm={confirmForget}
	onCancel={() => (pendingForget = null)}
/>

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
		color: var(--ink);
		font-weight: 600;
	}

	.reports-popover {
		position: absolute;
		right: 0;
		top: calc(100% + 8px);
		width: min(360px, calc(100vw - 32px));
		padding: 14px;
		z-index: 80;
	}

	.pop-head {
		padding-bottom: 8px;
		border-bottom: 1.5px solid var(--line);
		margin-bottom: 8px;
	}

	.pop-list {
		list-style: none;
		padding: 0;
		margin: 0;
		max-height: 320px;
		overflow-y: auto;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.pop-item {
		padding: 8px 10px;
		border-radius: 12px;
		background: var(--paper);
		border: 1px solid var(--line);
	}

	.pop-row {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.pop-link {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
		text-decoration: none;
		color: var(--ink);
		padding: 2px 0;
	}

	.pop-link:hover .pop-label {
		color: var(--orange);
	}

	.pop-label {
		font-size: 14px;
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.pop-meta {
		font-size: 11px;
		font-weight: 600;
		color: var(--muted);
	}

	.pop-actions {
		display: flex;
		align-items: center;
		gap: 4px;
		flex: none;
	}

	.icon-btn {
		width: 34px;
		height: 34px;
		border-radius: 999px;
		border: 1px solid transparent;
		background: transparent;
		color: var(--ink-2);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 0;
		transition: background-color 120ms ease, color 120ms ease, border-color 120ms ease;
	}

	.icon-btn:hover {
		background: var(--selected-soft);
		border-color: var(--control);
		color: var(--ink);
	}

	.icon-danger:hover {
		background: var(--rust-soft);
		border-color: var(--rust);
		color: var(--rust);
	}

	.rename-form {
		display: flex;
		align-items: center;
		gap: 6px;
	}

	.rename-input {
		flex: 1;
		min-width: 0;
		height: 34px;
		padding: 0 10px;
		border-radius: 8px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		font-size: 13px;
	}

	.save-btn {
		height: 34px;
		padding: 0 12px;
		border-radius: 999px;
		border: 1.5px solid var(--ink);
		background: var(--ink);
		color: var(--card);
		font-size: 12px;
		font-weight: 600;
		flex: none;
	}

	.save-btn:hover {
		background: var(--orange);
		border-color: var(--orange);
	}

	.quiz-cta {
		height: 44px;
		padding: 0 16px;
		font-size: 14px;
	}
</style>
