<script lang="ts">
	import '$lib/theme.css';
	import Header from '$lib/components/Header.svelte';
	import Footer from '$lib/components/Footer.svelte';

	let { children } = $props();
</script>

<a href="#main-content" class="skip-link">Skip to main content</a>
<Header />
<div id="main-content" class="page-main">
	{@render children()}
</div>
<Footer />

<style>
	.page-main {
		flex: 1 0 auto;
	}
</style>
