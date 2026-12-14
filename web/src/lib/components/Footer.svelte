<script lang="ts">
	import { page } from '$app/stores';

	const hideOnMobile = $derived(
		$page.url.pathname === '/' ||
			$page.url.pathname === '/quiz' ||
			$page.url.pathname === '/map'
	);
</script>

<footer class="site-footer" class:hide-mobile={hideOnMobile}>
	<div class="wrap footer-inner">
		<span class="footer-note">
			corpoethics is free and non-commercial. Scores come only from public records.
		</span>
		<nav aria-label="Footer" class="footer-nav">
			<a href="/about" class="footer-link">How scores work</a>
			<a href="/sources" class="footer-link">Sources</a>
		</nav>
	</div>
</footer>

<style>
	.site-footer {
		margin-top: auto;
		border-top: 3px solid var(--ink);
		background: var(--fill);
	}

	.footer-inner {
		padding-top: 24px;
		padding-bottom: 24px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
	}

	.footer-note {
		font-size: 14px;
		color: var(--ink-2);
	}

	.footer-nav {
		display: flex;
		gap: 8px;
	}

	.footer-link {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding: 0 10px;
		font-size: 14px;
		font-weight: 500;
		color: var(--ink);
	}

	@media (max-width: 899px) {
		.site-footer.hide-mobile {
			display: none;
		}

		.footer-nav {
			display: none;
		}
	}
</style>
