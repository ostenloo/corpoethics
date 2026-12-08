import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

const VALID_KINDS = new Set(['company', 'brand', 'product', 'fund', 'government', 'person']);

export const load: PageServerLoad = async ({ url, fetch }) => {
	const q = (url.searchParams.get('q') || '').trim();
	const rawKind = (url.searchParams.get('kind') || '').trim();
	const kind = VALID_KINDS.has(rawKind)
		? (rawKind as 'company' | 'brand' | 'product' | 'fund' | 'government' | 'person')
		: undefined;

	if (!q) {
		return { q: '', kind: kind ?? '', results: [], error: null };
	}

	const api = createServerApi(fetch);
	const { data, error } = await api.GET('/v1/search', {
		params: { query: { q, kind, limit: 30 } }
	});

	if (error) {
		return {
			q,
			kind: kind ?? '',
			results: [],
			error: error.detail || 'Search failed. Please try again.'
		};
	}

	return {
		q,
		kind: kind ?? '',
		results: data?.results ?? [],
		error: null
	};
};
