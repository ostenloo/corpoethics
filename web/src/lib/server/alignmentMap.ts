import { error } from '@sveltejs/kit';
import { createServerApi } from '$lib/server/api';
import type { MapCompany } from '$lib/map/model';

export interface ReportLayer {
	profileId: string;
	/** null when the reader has not answered enough political statements to be placed. */
	you: { economy: number; choices: number } | null;
	youAnswered: number;
	placed: { entity_id: string; products: string[] }[];
	unplaced: { entity_id: string; slug: string; name: string; products: string[] }[];
}

export interface AlignmentMapData {
	companies: MapCompany[];
	count: number;
	highlight: string | null;
	report: ReportLayer | null;
	reportStatus: 'none' | 'ok' | 'missing' | 'failed';
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * One loader for /map, /map/canvas and /map/wasm, so the three renderers cannot drift
 * apart in what they are given.
 */
export async function loadAlignmentMap(
	url: URL,
	fetch: typeof globalThis.fetch,
	setHeaders: (h: Record<string, string>) => void
): Promise<AlignmentMapData> {
	const api = createServerApi(fetch);
	const highlight = url.searchParams.get('company');
	const reportParam = url.searchParams.get('report');
	const validReport = reportParam && UUID.test(reportParam) ? reportParam : null;

	// Sharing a ?report= URL shares the reader's political position, so it must never
	// sit in a shared cache.
	if (reportParam) setHeaders({ 'cache-control': 'private, no-store' });

	const [pub, rep] = await Promise.all([
		api.GET('/v1/politics/map'),
		validReport
			? api.GET('/v1/profiles/{id}/map', { params: { path: { id: validReport } } })
			: Promise.resolve(null)
	]);

	if (pub.error || !pub.data) {
		throw error(502, 'Could not load the alignment map right now.');
	}

	const companies = (pub.data.companies ?? []) as MapCompany[];
	const base: AlignmentMapData = {
		companies,
		count: pub.data.count ?? companies.length,
		highlight,
		report: null,
		reportStatus: 'none'
	};

	if (!reportParam) return base;
	// A bad report id is a bad link, not a broken map.
	if (!validReport) return { ...base, reportStatus: 'missing' };
	if (!rep) return { ...base, reportStatus: 'failed' };

	const status = rep.response?.status;
	if (status === 404 || status === 400) return { ...base, reportStatus: 'missing' };
	if (rep.error || !rep.data) return { ...base, reportStatus: 'failed' };

	const m = rep.data;
	const byId = new Map(companies.map((c) => [c.entity_id, c]));

	// Products are grouped by owner. Swaps are deliberately excluded (spec-v4 §1): the
	// backend currently suggests alphabetically-first companies, and showing them would
	// undermine everything beside them.
	const productsByOwner = new Map<string, string[]>();
	for (const p of m.products ?? []) {
		const list = productsByOwner.get(p.owner) ?? [];
		if (p.label && !list.includes(p.label)) list.push(p.label);
		productsByOwner.set(p.owner, list);
	}

	const placed: ReportLayer['placed'] = [];
	const unplaced: ReportLayer['unplaced'] = [];

	for (const [ownerId, products] of productsByOwner) {
		const inField = byId.get(ownerId);
		if (inField) {
			placed.push({ entity_id: ownerId, products });
			continue;
		}
		// The two endpoints are computed at different times, so a profile can know a
		// position the public field has not picked up yet. Append it rather than
		// dropping the reader's own company.
		const own = (m.companies ?? []).find((c) => c.entity_id === ownerId);
		if (own?.placed && own.economy != null && own.choices != null) {
			const added: MapCompany = {
				entity_id: own.entity_id,
				slug: own.slug ?? own.entity_id,
				name: own.name,
				economy: own.economy,
				choices: own.choices
			};
			companies.push(added);
			byId.set(ownerId, added);
			placed.push({ entity_id: ownerId, products });
			continue;
		}
		unplaced.push({
			entity_id: ownerId,
			slug: own?.slug ?? ownerId,
			name: own?.name ?? 'This company',
			products
		});
	}
	unplaced.sort((a, b) => a.name.localeCompare(b.name));

	// Never fall back to 0: that drew people at a made-up origin.
	const you =
		m.has_political_position && m.you?.economy != null && m.you?.choices != null
			? { economy: m.you.economy, choices: m.you.choices }
			: null;

	return {
		...base,
		companies,
		count: companies.length,
		report: {
			profileId: validReport,
			you,
			youAnswered: (m.you?.answered_economy ?? 0) + (m.you?.answered_choices ?? 0),
			placed,
			unplaced
		},
		reportStatus: 'ok'
	};
}
