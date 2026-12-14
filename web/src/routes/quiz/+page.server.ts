import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ url, fetch }) => {
	const api = createServerApi(fetch);

	const [quizRes, categoriesRes] = await Promise.all([
		api.GET('/v1/quiz'),
		api.GET('/v1/categories')
	]);

	const editId = (url.searchParams.get('edit') || '').trim() || null;

	return {
		quiz: quizRes.data ?? {
			modes: ['values'],
			values: { questions: [], counts: { short: 0, medium: 0, long: 0 } },
			politics: { available: false, statements: [], counts: { short: 0, medium: 0, long: 0 } }
		},
		categories: categoriesRes.data?.categories ?? [],
		editId
	};
};
