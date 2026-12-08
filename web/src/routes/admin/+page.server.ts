import { fail, redirect } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { createServerApi } from '$lib/server/api';
import { ADMIN_COOKIE } from '$lib/server/auth';

const VALID_REVIEW_KINDS = new Set([
	'party_match',
	'ownership_conflict',
	'extraction',
	'feedback',
	'dedupe',
	'ownership_cycle',
	'identifier_clash'
]);

export const load: PageServerLoad = async ({ url, fetch }) => {
	const tab = (url.searchParams.get('kind') || 'party_match').trim();
	const api = createServerApi(fetch, true);

	const reviewKind = VALID_REVIEW_KINDS.has(tab)
		? (tab as
				| 'party_match'
				| 'ownership_conflict'
				| 'extraction'
				| 'feedback'
				| 'dedupe'
				| 'ownership_cycle'
				| 'identifier_clash')
		: 'party_match';

	const [reviewRes, unresolvedRes, llmRes] = await Promise.all([
		api.GET('/v1/admin/review', {
			params: { query: { kind: reviewKind, limit: 50 } }
		}),
		api.GET('/v1/admin/unresolved', {
			params: { query: { limit: 50 } }
		}),
		api.GET('/v1/admin/llm')
	]);

	return {
		activeTab: tab,
		reviewItems: reviewRes.data?.items ?? [],
		openByKind: reviewRes.data?.open_by_kind ?? {},
		decidedLastHour: reviewRes.data?.decided_last_hour ?? 0,
		unresolvedItems: unresolvedRes.data?.items ?? [],
		llm: llmRes.data ?? null
	};
};

export const actions: Actions = {
	decide: async ({ request, fetch }) => {
		const fd = await request.formData();
		const id = Number(fd.get('id'));
		const action = String(fd.get('action') ?? '');
		const entityId = String(fd.get('entity_id') ?? '').trim();
		const role = String(fd.get('role') ?? '').trim();
		const note = String(fd.get('note') ?? '').trim();

		// Optional inline correction when accepting a feedback item
		const corrField = String(fd.get('corr_field') ?? '').trim();
		const corrValue = String(fd.get('corr_value') ?? '').trim();
		const corrTargetKind = String(fd.get('corr_target_kind') ?? '').trim();
		const corrTargetId = String(fd.get('corr_target_id') ?? '').trim();
		const corrReason = String(fd.get('corr_reason') ?? '').trim();

		if (!id || !['confirm', 'reject', 'skip'].includes(action)) {
			return fail(400, { error: 'Invalid review decision.' });
		}

		const body: Record<string, unknown> = { action };
		if (entityId) body.entity_id = entityId;
		if (role) body.role = role;
		if (note) body.note = note;
		if (
			action === 'confirm' &&
			corrField &&
			corrValue &&
			(corrTargetKind === 'entity' || corrTargetKind === 'incident') &&
			corrTargetId
		) {
			let parsedVal: unknown = corrValue;
			if (corrField === 'severity' || corrField === 'penalty_usd') {
				const num = Number(corrValue);
				if (!Number.isNaN(num)) parsedVal = num;
			}
			body.correction = {
				target_kind: corrTargetKind,
				target_id: corrTargetId,
				field: corrField,
				new_value: parsedVal,
				reason: corrReason || note || 'Accepted from error report'
			};
		}

		const api = createServerApi(fetch, true);
		const { error } = await api.POST('/v1/admin/review/{id}', {
			params: { path: { id } },
			body: body as never
		});
		if (error) {
			return fail(400, { error: error.detail || 'Could not save decision.' });
		}
		return { ok: true };
	},

	unresolved: async ({ request, fetch }) => {
		const fd = await request.formData();
		const norm = String(fd.get('norm') ?? '').trim();
		const action = String(fd.get('action') ?? '').trim();
		const entityId = String(fd.get('entity_id') ?? '').trim();
		const rawExample = String(fd.get('raw_example') ?? '').trim();

		if (!norm || (action !== 'attach' && action !== 'drop')) {
			return fail(400, { error: 'Invalid unresolved input action.' });
		}
		const api = createServerApi(fetch, true);
		const { error } = await api.POST('/v1/admin/unresolved/{norm}', {
			params: { path: { norm } },
			body: {
				action: action as 'attach' | 'drop',
				entity_id: entityId || undefined,
				raw_example: rawExample || undefined
			}
		});
		if (error) {
			return fail(400, { error: error.detail || 'Could not update unresolved input.' });
		}
		return { ok: true };
	},

	logout: async ({ cookies }) => {
		cookies.delete(ADMIN_COOKIE, { path: '/admin' });
		throw redirect(303, '/admin/login');
	}
};
