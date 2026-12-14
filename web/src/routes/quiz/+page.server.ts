import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ url, fetch }) => {
	const api = createServerApi(fetch);
	const rawSeed = url.searchParams.get('seed');
	const seedParam = rawSeed && /^-?\d+$/.test(rawSeed) ? Number(rawSeed) : undefined;

	const [quizRes, categoriesRes] = await Promise.all([
		api.GET('/v1/quiz', seedParam !== undefined ? { params: { query: { seed: seedParam } } } : {}),
		api.GET('/v1/categories')
	]);

	const editId = (url.searchParams.get('edit') || '').trim() || null;

	return {
		quiz: quizRes.data ?? {
			quiz_version: 4,
			seed: seedParam ?? 1,
			modes: [],
			values: { available: false, issues: [], counts: { short: 0, medium: 0, long: 0 } },
			politics: { available: false, statements: [], counts: { short: 0, medium: 0, long: 0 } }
		},
		categories: categoriesRes.data?.categories ?? [],
		editId
	};
};
