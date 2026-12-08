<script lang="ts">
	interface Props {
		active?: 'home' | 'about' | 'sources' | 'report' | 'entity';
		editHref?: string;
		onCopyLink?: () => void;
		copied?: boolean;
	}

	let { active = 'home', editHref, onCopyLink, copied = false }: Props = $props();
</script>

<header class="site-header">
	<div class="container header-inner">
		<a href="/" class="brand">corpoethics</a>
		<nav aria-label="Primary" class="nav">
			{#if active === 'report'}
				<a href="#methods" class="nav-link">How scores work</a>
				{#if editHref}
					<a href={editHref} class="btn btn-outline">Edit answers</a>
				{/if}
				{#if onCopyLink}
					<button type="button" class="btn btn-dark" onclick={onCopyLink}>
						{copied ? 'Link copied' : 'Copy link'}
					</button>
				{/if}
			{:else}
				{#if active !== 'home'}
					<a href="/search" class="nav-link">Search</a>
				{/if}
				{#if active !== 'about'}
					<a href="/about" class="nav-link">How scores work</a>
				{/if}
				{#if active !== 'sources'}
					<a href="/sources" class="nav-link">Sources</a>
				{/if}
				<a href="/quiz" class="btn btn-primary">Take the quiz</a>
			{/if}
		</nav>
	</div>
</header>

<style>
	.site-header {
		border-bottom: 1px solid var(--border);
		background: var(--bg);
	}

	.header-inner {
		min-height: 64px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding-block: 8px;
	}

	.brand {
		font-family: var(--font-display);
		font-weight: 700;
		font-size: 20px;
		letter-spacing: -0.3px;
		color: var(--ink);
		text-decoration: none;
	}

	.brand:hover {
		color: var(--accent);
	}

	.nav {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.nav-link {
		padding: 10px 10px;
		font-size: 14px;
		color: var(--ink-muted);
		text-decoration: none;
		border-radius: 8px;
	}

	.nav-link:hover {
		color: var(--ink);
	}
</style>
