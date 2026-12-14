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
	/**
	 * Set when `?company=` named a brand and the highlight was moved up to the company
	 * that actually holds the position — `{ name: 'Doritos', slug: 'doritos' }`. The
	 * page says whose dot the reader is really looking at.
	 */
	highlightVia: { name: string; slug: string } | null;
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
	// sit in a shared cache -- `private` keeps it in the one browser that asked. It is
	// still cacheable there: a reload used to recompute the whole report, and no-store
	// bought nothing that `private` does not already give, beyond hiding it from the
	// back button on a shared machine.
	//
	// Without a report the page is the same for everyone -- the header's saved reports
	// are read from localStorage after hydration, so nothing reader-specific is ever
	// rendered here. SvelteKit otherwise stamps `private, no-store` on the data
	// response, which made every visit refetch ~145KB of positions that change only
	// when the scores are recomputed. Let the browser keep it, and serve it stale
	// while revalidating so a recompute still reaches readers within the hour.
	setHeaders({
		'cache-control': reportParam
			? 'private, max-age=300, stale-while-revalidate=3600'
			: 'public, max-age=300, stale-while-revalidate=3600'
	});

	const [pub, rep] = await Promise.all([
		api.GET('/v1/politics/map'),
		validReport
			? api.GET('/v1/profiles/{id}/map', { params: { path: { id: validReport } } })
			: Promise.resolve(null)
	]);

	if (pub.response?.status === 429) {
		throw error(429, 'Too many requests. Please wait a moment and try again.');
	}
	if (pub.error || !pub.data) {
		throw error(502, 'Could not load the alignment map right now.');
	}

	const companies = (pub.data.companies ?? []) as MapCompany[];
	const { slug: resolved, via } = await resolveHighlight(api, companies, highlight);
	const base: AlignmentMapData = {
		companies,
		count: pub.data.count ?? companies.length,
		highlight: resolved,
		highlightVia: via,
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

/**
 * A brand is never on this map: the PAC belongs to the company that owns it, so
 * /e/doritos shows PepsiCo's giving and PepsiCo is the dot. Resolve a slug that is
 * not in the field to its ultimate parent — the same rollup the political endpoint
 * does — rather than telling the reader their company has no PAC giving when the
 * page they came from just showed them some.
 *
 * Costs one extra request, and only on a miss.
 */
async function resolveHighlight(
	api: ReturnType<typeof createServerApi>,
	companies: MapCompany[],
	slug: string | null
): Promise<{ slug: string | null; via: { name: string; slug: string } | null }> {
	if (!slug || companies.some((c) => c.slug === slug)) return { slug, via: null };

	const ent = await api.GET('/v1/entities/{id}', { params: { path: { id: slug } } });
	const parentId = ent.data?.ultimate_parent_id;
	const name = ent.data?.entity?.name;
	if (!parentId || !name || parentId === ent.data?.entity?.id) return { slug, via: null };

	const owner = companies.find((c) => c.entity_id === parentId);
	// The parent may be unplaced too, in which case this is a genuine miss.
	if (!owner) return { slug, via: null };
	return { slug: owner.slug, via: { name, slug } };
}
