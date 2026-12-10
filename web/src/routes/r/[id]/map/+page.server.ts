import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ params, fetch }) => {
	const api = createServerApi(fetch);
	const { data, error: apiErr, response } = await api.GET('/v1/profiles/{id}/map', {
		params: { path: { id: params.id } }
	});

	if (response?.status === 404 || response?.status === 400) {
		throw error(404, 'This alignment map could not be found.');
	}
	if (apiErr || !data) {
		throw error(502, apiErr?.detail || 'Could not load the alignment map right now.');
	}

	return {
		profileId: params.id,
		map: data
	};
};
