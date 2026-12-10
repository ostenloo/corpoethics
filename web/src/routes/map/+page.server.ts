import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ url, fetch }) => {
	const api = createServerApi(fetch);
	const { data, error: apiErr } = await api.GET('/v1/politics/map');

	if (apiErr || !data) {
		throw error(502, 'Could not load the alignment map right now.');
	}

	// ?company=<slug> highlights one company without filtering the rest away: the
	// point of arriving here from a company page is to see it among all the others.
	const highlight = url.searchParams.get('company');

	return {
		companies: data.companies ?? [],
		count: data.count ?? 0,
		highlight
	};
};
