import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ params, fetch }) => {
	const api = createServerApi(fetch);
	const { data, error: apiErr, response } = await api.GET('/v1/profiles/{id}/report', {
		params: { path: { id: params.id } }
	});

	if (response?.status === 404 || response?.status === 400) {
		throw error(404, 'This report could not be found. It may have been deleted.');
	}
	if (response?.status === 429) {
		throw error(429, apiErr?.detail || 'Too many requests. Please wait a moment and try again.');
	}
	if (apiErr || !data) {
		throw error(502, apiErr?.detail || 'Could not load your report right now.');
	}

	return {
		profileId: params.id,
		report: data
	};
};
