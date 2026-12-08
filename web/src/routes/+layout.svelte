<script lang="ts">
	import '$lib/styles/tokens.css';
	import '$lib/styles/global.css';

	let { children } = $props();
</script>

<a href="#main-content" class="skip-link">Skip to main content</a>
{@render children()}
