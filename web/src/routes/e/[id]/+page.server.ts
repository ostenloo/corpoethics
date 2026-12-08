import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';

const VALID_STATUSES = new Set([
	'allegation',
	'charged',
	'settled',
	'adjudicated',
	'admitted',
	'dismissed',
	'overturned'
]);

export const load: PageServerLoad = async ({ params, url, fetch }) => {
	const api = createServerApi(fetch);
	const id = params.id;

	const scopeParam = url.searchParams.get('scope') === 'own' ? 'own' : 'group';
	const issueParam = (url.searchParams.get('issue') || '').trim() || undefined;
	const rawStatus = (url.searchParams.get('status') || '').trim();
	const statusParam = VALID_STATUSES.has(rawStatus)
		? (rawStatus as
				| 'allegation'
				| 'charged'
				| 'settled'
				| 'adjudicated'
				| 'admitted'
				| 'dismissed'
				| 'overturned')
		: undefined;
	const sinceParam = (url.searchParams.get('since') || '').trim() || undefined;
	const incCursor = (url.searchParams.get('cursor') || '').trim() || undefined;
	const subCursor = (url.searchParams.get('sub_cursor') || '').trim() || undefined;

	const entityRes = await api.GET('/v1/entities/{id}', {
		params: { path: { id } }
	});

	if (entityRes.response?.status === 404 || entityRes.response?.status === 400) {
		throw error(404, 'Entity not found.');
	}
	if (entityRes.error || !entityRes.data?.entity) {
		throw error(502, entityRes.error?.detail || 'Could not load this entity.');
	}

	const [lineageRes, subsRes, incidentsRes, scoresRes, politicalRes, issuesRes] = await Promise.all(
		[
			api.GET('/v1/entities/{id}/lineage', { params: { path: { id } } }),
			api.GET('/v1/entities/{id}/subsidiaries', {
				params: { path: { id }, query: { limit: 25, cursor: subCursor } }
			}),
			api.GET('/v1/entities/{id}/incidents', {
				params: {
					path: { id },
					query: {
						scope: scopeParam,
						issue: issueParam,
						status: statusParam,
						since: sinceParam,
						cursor: incCursor,
						limit: 25
					}
				}
			}),
			api.GET('/v1/entities/{id}/scores', { params: { path: { id } } }),
			api.GET('/v1/entities/{id}/political', { params: { path: { id } } }),
			api.GET('/v1/issues')
		]
	);

	return {
		entity: entityRes.data.entity,
		identifiers: entityRes.data.identifiers ?? {},
		categories: entityRes.data.categories ?? [],
		positiveSignals: entityRes.data.positive_signals ?? [],
		ultimateParentId: entityRes.data.ultimate_parent_id ?? id,
		lineage: lineageRes.data?.lineage ?? [],
		minorityOwners: lineageRes.data?.minority_owners ?? [],
		hasConflict: lineageRes.data?.has_conflict ?? false,
		subsidiaries: subsRes.data?.subsidiaries ?? [],
		subNextCursor: subsRes.data?.next_cursor ?? null,
		incidents: incidentsRes.data?.incidents ?? [],
		incNextCursor: incidentsRes.data?.next_cursor ?? null,
		scores: scoresRes.data?.group_scores ?? [],
		ownScores: scoresRes.data?.own_scores ?? [],
		political: politicalRes.data?.summary ?? null,
		issues: issuesRes.data?.issues ?? [],
		filters: {
			scope: scopeParam,
			issue: issueParam ?? '',
			status: statusParam ?? '',
			since: sinceParam ?? ''
		}
	};
};
