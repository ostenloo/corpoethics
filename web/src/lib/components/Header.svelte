<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/stores';
	import {
		forgetSavedReport,
		renameSavedReport,
		subscribeSavedReports,
		type SavedReport
	} from '$lib/reports';

	let reports = $state<SavedReport[]>([]);
	let menuOpen = $state(false);
	let editingId = $state<string | null>(null);
	let editingLabel = $state('');
	let menuWrap = $state<HTMLDivElement | null>(null);

	onMount(() => {
		const unsub = subscribeSavedReports((list) => {
			reports = list;
		});
		const onDocClick = (e: MouseEvent) => {
			if (menuOpen && menuWrap && !menuWrap.contains(e.target as Node)) {
				menuOpen = false;
				editingId = null;
			}
		};
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape' && menuOpen) {
				menuOpen = false;
				editingId = null;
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

	function startRename(r: SavedReport) {
		editingId = r.id;
		editingLabel = r.label;
	}

	function commitRename(id: string) {
		if (editingLabel.trim()) {
			renameSavedReport(id, editingLabel);
		}
		editingId = null;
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
						<div class="reports-popover card-ink-shadow" role="region" aria-label="Saved reports on this device">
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
													type="text"
													bind:value={editingLabel}
													aria-label="Report label"
													maxlength="60"
													class="rename-input"
												/>
												<button type="submit" class="mini-btn">Save</button>
											</form>
										{:else}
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
													class="mini-btn"
													aria-label="Rename {r.label}"
													onclick={() => startRename(r)}
												>
													Rename
												</button>
												<button
													type="button"
													class="mini-btn mini-danger"
													aria-label="Forget {r.label} from this device"
													onclick={() => forgetSavedReport(r.id)}
												>
													Forget
												</button>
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
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 8px 10px;
		border-radius: 12px;
		background: var(--paper);
		border: 1px solid var(--line);
	}

	.pop-link {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		text-decoration: none;
		color: var(--ink);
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
		flex: none;
	}

	.pop-actions {
		display: flex;
		gap: 8px;
	}

	.mini-btn {
		padding: 4px 10px;
		min-height: 30px;
		border-radius: 999px;
		border: 1px solid var(--control);
		background: var(--card);
		color: var(--ink);
		font-size: 12px;
		font-weight: 600;
	}

	.mini-btn:hover {
		background: var(--selected-soft);
	}

	.mini-danger {
		color: var(--rust);
		border-color: var(--rust);
	}

	.rename-form {
		display: flex;
		gap: 6px;
	}

	.rename-input {
		flex: 1;
		min-width: 0;
		padding: 5px 10px;
		border-radius: 8px;
		border: 1.5px solid var(--ink);
		background: var(--card);
		font-size: 13px;
	}

	.quiz-cta {
		height: 44px;
		padding: 0 16px;
		font-size: 14px;
	}
</style>
