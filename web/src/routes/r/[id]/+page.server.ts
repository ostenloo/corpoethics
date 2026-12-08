import { error, redirect } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ params, fetch }) => {
	const api = createServerApi(fetch);
	const { data, error: apiErr, response } = await api.GET('/v1/profiles/{id}/report', {
		params: { path: { id: params.id } }
	});

	if (response?.status === 404 || response?.status === 400) {
		throw error(404, 'This report could not be found. It may have been deleted.');
	}
	if (apiErr || !data) {
		throw error(502, apiErr?.detail || 'Could not load your report right now.');
	}

	return {
		profileId: params.id,
		report: data
	};
};

export const actions: Actions = {
	delete: async ({ params, fetch }) => {
		const api = createServerApi(fetch);
		await api.DELETE('/v1/profiles/{id}', {
			params: { path: { id: params.id } }
		});
		throw redirect(303, '/?deleted=1');
	}
};
