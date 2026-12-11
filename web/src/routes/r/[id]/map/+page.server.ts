import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ params, fetch }) => {
	const api = createServerApi(fetch);

	// Two loads in parallel. The report's own map carries the reader's position and
	// their companies; the public map supplies every placed company as background.
	// Without that backdrop this page is usually blank — across six real reports only
	// 3 of 47 companies could be placed, and two reports plotted nothing at all.
	const [own, all] = await Promise.all([
		api.GET('/v1/profiles/{id}/map', { params: { path: { id: params.id } } }),
		api.GET('/v1/politics/map')
	]);

	if (own.response?.status === 404 || own.response?.status === 400) {
		throw error(404, 'This alignment map could not be found.');
	}
	if (own.error || !own.data) {
		throw error(502, own.error?.detail || 'Could not load the alignment map right now.');
	}

	return {
		profileId: params.id,
		map: own.data,
		// A failed backdrop is not worth failing the page over; it just renders empty.
		allCompanies: all.data?.companies ?? []
	};
};
