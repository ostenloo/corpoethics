import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ fetch }) => {
	const api = createServerApi(fetch);
	const [chainsRes, sourcesRes] = await Promise.all([
		api.GET('/v1/featured_chains'),
		api.GET('/v1/meta/sources')
	]);

	return {
		featuredChains: chainsRes.data?.chains ?? [],
		sources: sourcesRes.data?.sources ?? []
	};
};
