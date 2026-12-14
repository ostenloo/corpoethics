<script lang="ts">
	import '$lib/theme.css';
	import { navigating } from '$app/stores';
	import Header from '$lib/components/Header.svelte';
	import Footer from '$lib/components/Footer.svelte';

	let { children } = $props();

	// A client-side navigation blocks on the server load, and until it resolves the
	// old page stays on screen unchanged -- on a slow link /map leaves the reader
	// looking at a dead page for a second or more. Show a progress bar, but only once
	// the wait is long enough to notice: a bar that flashes for 150ms is just noise.
	const SHOW_AFTER_MS = 200;
	let pending = $state(false);

	$effect(() => {
		if (!$navigating) {
			pending = false;
			return;
		}
		const t = setTimeout(() => (pending = true), SHOW_AFTER_MS);
		return () => clearTimeout(t);
	});
</script>

<a href="#main-content" class="skip-link">Skip to main content</a>
{#if pending}
	<div class="nav-progress" role="status" aria-label="Loading the next page">
		<div class="nav-progress-bar"></div>
	</div>
{/if}
<Header />
<div id="main-content" class="page-main">
	{@render children()}
</div>
<Footer />

<style>
	.page-main {
		flex: 1 0 auto;
	}

	@media (max-width: 899px) {
		.page-main {
			display: flex;
			flex-direction: column;
		}
	}

	.nav-progress {
		position: fixed;
		inset: 0 0 auto;
		height: 3px;
		z-index: 100;
		background: var(--line-soft);
	}

	/* The load has no measurable progress, so the bar eases towards 90% and waits
	   there: it must never look finished while the page is still coming. */
	.nav-progress-bar {
		height: 100%;
		width: 0;
		background: var(--orange);
		animation: nav-progress 8s cubic-bezier(0.1, 0.8, 0.2, 1) forwards;
	}

	@keyframes nav-progress {
		0% {
			width: 0;
		}
		30% {
			width: 55%;
		}
		100% {
			width: 90%;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.nav-progress-bar {
			width: 90%;
			animation: none;
		}
	}
</style>
