import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

export const load: PageServerLoad = async ({ url, fetch }) => {
	const api = createServerApi(fetch);

	const [issuesRes, categoriesRes] = await Promise.all([
		api.GET('/v1/issues'),
		api.GET('/v1/categories')
	]);

	const editId = (url.searchParams.get('edit') || '').trim();
	let existingProfile = null;
	let existingChains: Record<string, string> = {};

	if (editId) {
		const profRes = await api.GET('/v1/profiles/{id}', {
			params: { path: { id: editId } }
		});
		if (profRes.data?.profile) {
			existingProfile = profRes.data.profile;
			const items = existingProfile.items ?? [];
			await Promise.all(
				items.map(async (it) => {
					if (!it.entity_id) return;
					const linRes = await api.GET('/v1/entities/{id}/lineage', {
						params: { path: { id: it.entity_id } }
					});
					const steps = linRes.data?.lineage ?? [];
					if (steps.length > 0) {
						existingChains[it.entity_id] = steps.map((s) => s.name).join(' → ');
					}
				})
			);
		}
	}

	return {
		issues: issuesRes.data?.issues ?? [],
		categories: categoriesRes.data?.categories ?? [],
		editId: existingProfile ? editId : null,
		existingProfile,
		existingChains
	};
};
