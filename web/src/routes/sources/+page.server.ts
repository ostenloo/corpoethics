import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ fetch }) => {
	const api = createServerApi(fetch);
	const { data, error } = await api.GET('/v1/meta/sources');

	if (error || !data) {
		return {
			sources: [],
			staleCount: 0,
			error: 'Could not load source metadata.'
		};
	}

	return {
		sources: data.sources ?? [],
		staleCount: data.stale_count ?? 0,
		error: null
	};
};
