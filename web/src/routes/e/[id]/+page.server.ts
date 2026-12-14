import { error, redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

// Company explorer (spec v3, "Company page"). The incident list's filters live in the
// query string so a filtered view can be shared or reloaded:
//   ?issue=<code>&company=<uuid>&window=10y|all&sort=newest|penalty
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export const load: PageServerLoad = async ({ params, url, fetch }) => {
	const api = createServerApi(fetch);
	const id = params.id;

	const issue = (url.searchParams.get('issue') || '').trim();
	const rawCompany = (url.searchParams.get('company') || '').trim();
	const company = UUID_RE.test(rawCompany) ? rawCompany : '';
	const window: '10y' | 'all' = url.searchParams.get('window') === 'all' ? 'all' : '10y';
	const sort: 'newest' | 'penalty' = url.searchParams.get('sort') === 'penalty' ? 'penalty' : 'newest';

	const entityRes = await api.GET('/v1/entities/{id}', { params: { path: { id } } });
	if (entityRes.response?.status === 404 || entityRes.response?.status === 400) {
		throw error(404, 'Entity not found.');
	}
	if (entityRes.response?.status === 429) {
		throw error(429, entityRes.error?.detail || 'Too many requests. Please wait a moment and try again.');
	}
	if (entityRes.error || !entityRes.data?.entity) {
		throw error(502, entityRes.error?.detail || 'Could not load this entity.');
	}

	const entity = entityRes.data.entity;
	if (entity.slug && id !== entity.slug) {
		throw redirect(301, `/e/${entity.slug}${url.search}`);
	}
	const entityId = entity.id;

	const incidentQuery = {
		scope: 'group' as const,
		window,
		sort,
		limit: sort === 'penalty' ? 20 : 10,
		...(issue ? { issue } : {}),
		...(company ? { company } : {})
	};

	const [lineageRes, explorerRes, incidentsRes, scoresRes, politicalRes, issuesRes] =
		await Promise.all([
			api.GET('/v1/entities/{id}/lineage', { params: { path: { id: entityId } } }),
			api.GET('/v1/entities/{id}/explorer', { params: { path: { id: entityId } } }),
			api.GET('/v1/entities/{id}/incidents', {
				params: { path: { id: entityId }, query: incidentQuery }
			}),
			api.GET('/v1/entities/{id}/scores', { params: { path: { id: entityId } } }),
			api.GET('/v1/entities/{id}/political', { params: { path: { id: entityId } } }),
			api.GET('/v1/issues')
		]);

	// A stale company filter (no longer in the group) falls back to the whole group
	// rather than failing the page.
	let incidents = incidentsRes.data;
	let companyFilter = company;
	if (!incidents && company) {
		companyFilter = '';
		const retry = await api.GET('/v1/entities/{id}/incidents', {
			params: {
				path: { id: entityId },
				query: { scope: 'group', window, sort, limit: sort === 'penalty' ? 20 : 10, ...(issue ? { issue } : {}) }
			}
		});
		incidents = retry.data;
	}

	if (explorerRes.response?.status === 429) {
		throw error(429, explorerRes.error?.detail || 'Too many requests. Please wait a moment and try again.');
	}
	if (!explorerRes.data) {
		throw error(502, explorerRes.error?.detail || 'Could not load this company’s record.');
	}

	return {
		entity,
		identifiers: entityRes.data.identifiers ?? {},
		categories: entityRes.data.categories ?? [],
		positiveSignals: entityRes.data.positive_signals ?? [],
		ultimateParentId: entityRes.data.ultimate_parent_id ?? entityId,
		lineage: lineageRes.data?.lineage ?? [],
		minorityOwners: lineageRes.data?.minority_owners ?? [],
		hasConflict: lineageRes.data?.has_conflict ?? false,
		explorer: explorerRes.data,
		incidents: incidents?.incidents ?? [],
		incNextCursor: incidents?.next_cursor ?? null,
		incTotal: incidents?.total ?? 0,
		yearCounts: incidents?.year_counts ?? [],
		ownScores: scoresRes.data?.own_scores ?? [],
		groupScores: scoresRes.data?.group_scores ?? [],
		political: politicalRes.data?.summary ?? null,
		issues: issuesRes.data?.issues ?? [],
		filters: { issue, company: companyFilter, window, sort }
	};
};
