import http from 'node:http';
import crypto from 'node:crypto';

const PORT = 4188;

const ENTITIES = {
	'11111111-1111-4111-8111-111111111111': {
		id: '11111111-1111-4111-8111-111111111111',
		slug: 'morningside-coffee',
		kind: 'brand',
		name: 'Morningside Coffee',
		country: 'US',
		ultimate_parent_id: '22222222-2222-4222-8222-222222222222',
		lineage: [
			{
				depth: 1,
				id: '22222222-2222-4222-8222-222222222222',
				slug: 'halvard-group',
				name: 'Halvard Group',
				kind: 'company',
				relation: 'brand_of',
				since: '2011-01-01',
				sources: ['sec'],
				conflict: false
			}
		]
	},
	'22222222-2222-4222-8222-222222222222': {
		id: '22222222-2222-4222-8222-222222222222',
		slug: 'halvard-group',
		kind: 'company',
		name: 'Halvard Group',
		country: 'US',
		is_public: true,
		revenue_usd: 12500000000,
		revenue_year: 2025,
		ultimate_parent_id: '22222222-2222-4222-8222-222222222222',
		lineage: []
	},
	'33333333-3333-4333-8333-333333333333': {
		id: '33333333-3333-4333-8333-333333333333',
		slug: 'field-and-fern-roasters',
		kind: 'company',
		name: 'Field & Fern Roasters',
		country: 'US',
		ultimate_parent_id: '33333333-3333-4333-8333-333333333333',
		lineage: []
	},
	'44444444-4444-4444-8444-444444444444': {
		id: '44444444-4444-4444-8444-444444444444',
		slug: 'lumen-x2',
		kind: 'brand',
		name: 'Lumen X2',
		country: 'US',
		ultimate_parent_id: '55555555-5555-4555-8555-555555555555',
		lineage: [
			{
				depth: 1,
				id: '55555555-5555-4555-8555-555555555555',
				slug: 'lumen-devices',
				name: 'Lumen Devices',
				kind: 'company',
				relation: 'product_of',
				since: '2018-01-01',
				sources: ['wikidata'],
				conflict: false
			}
		]
	},
	'55555555-5555-4555-8555-555555555555': {
		id: '55555555-5555-4555-8555-555555555555',
		slug: 'lumen-devices',
		kind: 'company',
		name: 'Lumen Devices',
		country: 'US',
		ultimate_parent_id: '55555555-5555-4555-8555-555555555555',
		lineage: []
	},
	'66666666-6666-4666-8666-666666666666': {
		id: '66666666-6666-4666-8666-666666666666',
		slug: 'northwind-mobile',
		kind: 'company',
		name: 'Northwind Mobile',
		country: 'US',
		ultimate_parent_id: '66666666-6666-4666-8666-666666666666',
		lineage: []
	}
};

function findEntity(idOrSlug) {
	if (ENTITIES[idOrSlug]) return ENTITIES[idOrSlug];
	return Object.values(ENTITIES).find((e) => e.slug === idOrSlug) || null;
}

const QUIZ_VALUES = [
	{ id: 'product_safety', issue_code: 'consumer.product_safety', text: '…sells unsafe food, drugs, cars or other products?', lists: ['short', 'medium', 'long'] },
	{ id: 'pollution', issue_code: 'env.pollution', text: '…pollutes the air or water, or mishandles hazardous waste?', lists: ['short', 'medium', 'long'] },
	{ id: 'fraud', issue_code: 'consumer.fraud_deception', text: '…deceives or defrauds its customers?', lists: ['short', 'medium', 'long'] },
	{ id: 'worker_safety', issue_code: 'labor.worker_safety', text: '…puts its workers in unsafe conditions?', lists: ['short', 'medium', 'long'] },
	{ id: 'bribery', issue_code: 'gov.bribery_corruption', text: '…bribes officials or pays kickbacks?', lists: ['short', 'medium', 'long'] },
	{ id: 'antitrust', issue_code: 'gov.antitrust', text: '…fixes prices or illegally shuts out competitors?', lists: ['medium', 'long'] },
	{ id: 'sanctions', issue_code: 'hr.conflict_sanctions', text: '…breaks sanctions or deals with sanctioned regimes?', lists: ['medium', 'long'] },
	{ id: 'tax', issue_code: 'gov.tax_avoidance', text: '…evades taxes or uses abusive tax schemes?', lists: ['medium', 'long'] },
	{ id: 'securities', issue_code: 'gov.securities_fraud', text: '…cooks its books or misleads investors?', lists: ['long'] },
	{ id: 'habitat', issue_code: 'env.deforestation_biodiversity', text: '…destroys forests or harms protected species?', lists: ['long'] }
];

const QUIZ_POLITICS = [
	{ id: 'corp_tax', axis: 'economy', direction: 1, text: 'Corporate tax rates should stay low to encourage investment.', lists: ['short', 'medium', 'long'] },
	{ id: 'min_wage', axis: 'economy', direction: -1, text: 'The federal minimum wage should be raised.', lists: ['short', 'medium', 'long'] },
	{ id: 'health_private', axis: 'economy', direction: 1, text: 'Health insurance should be left mostly to the private market.', lists: ['short', 'medium', 'long'] },
	{ id: 'abortion', axis: 'choices', direction: 1, text: 'Abortion should be legal in most cases.', lists: ['short', 'medium', 'long'] },
	{ id: 'background', axis: 'choices', direction: -1, text: 'All gun purchases should require a background check.', lists: ['short', 'medium', 'long'] },
	{ id: 'marijuana', axis: 'choices', direction: -1, text: 'Marijuana should stay illegal under federal law.', lists: ['short', 'medium', 'long'] },
	{ id: 'drug_prices', axis: 'economy', direction: -1, text: 'The government should negotiate or cap prescription drug prices.', lists: ['medium', 'long'] },
	{ id: 'dereg', axis: 'economy', direction: 1, text: 'Federal regulations on businesses should be reduced.', lists: ['medium', 'long'] }
];

const profiles = new Map();

// Fixture reports so the merged map can be tested without walking the quiz.
// FIXTURE_PLACED has an owner that is in the public field; FIXTURE_EMPTY has one that
// is not, which is the common case in production (about 3 of 47 of a reader's
// companies can be placed).
export const FIXTURE_PLACED = 'aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa';
export const FIXTURE_EMPTY = 'bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb';
export const FIXTURE_CROWDED_YOU = 'cccccccc-3333-4333-8333-cccccccccccc';

profiles.set(FIXTURE_PLACED, {
	id: FIXTURE_PLACED,
	created_at: '2026-12-01T00:00:00Z',
	updated_at: '2026-12-01T00:00:00Z',
	mode: 'both',
	length: 'short',
	values_answers: {},
	politics_answers: { corp_tax: 2, min_wage: -1, abortion: 1, guns: -2 },
	items: [{ id: 'i1', raw_input: 'Morningside Coffee', entity_id: '11111111-1111-4111-8111-111111111111', usage: 'daily' }],
	fit_politics_weight: 0.5,
	edit_token: 'fixture-token'
});

profiles.set(FIXTURE_EMPTY, {
	id: FIXTURE_EMPTY,
	created_at: '2026-12-01T00:00:00Z',
	updated_at: '2026-12-01T00:00:00Z',
	mode: 'both',
	length: 'short',
	values_answers: {},
	politics_answers: { corp_tax: -2, min_wage: 2, abortion: -1, guns: 1 },
	items: [{ id: 'i1', raw_input: 'Lumen X2', entity_id: '55555555-5555-4555-8555-555555555555', usage: 'weekly' }],
	fit_politics_weight: 0.5,
	edit_token: 'fixture-token'
});

profiles.set(FIXTURE_CROWDED_YOU, {
	id: FIXTURE_CROWDED_YOU,
	created_at: '2026-12-01T00:00:00Z',
	updated_at: '2026-12-01T00:00:00Z',
	mode: 'both',
	length: 'short',
	values_answers: {},
	politics_answers: { corp_tax: -2, min_wage: 2, abortion: -2, guns: 2 },
	items: [{ id: 'i1', raw_input: 'Morningside Coffee', entity_id: '11111111-1111-4111-8111-111111111111', usage: 'daily' }],
	fit_politics_weight: 0.5,
	edit_token: 'fixture-token'
});

function env(data) {
	return {
		as_of: '2026-12-08T00:00:00Z',
		scoring_version: '2026.12.3',
		attribution: [{ source: 'echo', license: 'Public domain', text: 'US EPA ECHO' }],
		...data
	};
}

function send(res, status, body, contentType = 'application/json') {
	const raw = body == null ? '' : JSON.stringify(body);
	res.writeHead(status, { 'Content-Type': contentType });
	res.end(raw);
}

function problem(res, status, title, detail) {
	send(res, status, { type: 'about:blank', title, status, detail }, 'application/problem+json');
}

function readJson(req) {
	return new Promise((resolve) => {
		let buf = '';
		req.on('data', (c) => (buf += c));
		req.on('end', () => {
			try {
				resolve(buf ? JSON.parse(buf) : {});
			} catch {
				resolve({});
			}
		});
	});
}

function buildReport(prof) {
	const mode = prof.mode || 'values';
	const hasPol = mode !== 'values';
	const me = hasPol ? { economy: -22, choices: 34, answered_economy: 3, answered_choices: 3 } : {};

	const prods = [];
	const items = prof.items || [];
	for (const it of items) {
		const ent = ENTITIES[it.entity_id];
		if (!ent) continue;
		const isCoffee = ent.id === '11111111-1111-4111-8111-111111111111' || ent.id === '22222222-2222-4222-8222-222222222222';
		if (isCoffee) {
			prods.push({
				item_id: it.raw_input,
				label: ent.name,
				usage: it.usage || 'weekly',
				category: 'Coffee',
				lineage: [
					{ entity_id: ent.id, slug: ent.slug, name: ent.name, kind: ent.kind },
					{ entity_id: '22222222-2222-4222-8222-222222222222', slug: 'halvard-group', name: 'Halvard Group', kind: 'company', relation: 'brand_of' }
				],
				incidents: [
					{
						id: '99999999-9999-4999-8999-999999999999',
						title: 'Wastewater discharge violations at 3 plants',
						status: 'settled',
						status_phrase: 'Settled',
						agency: 'EPA',
						year: 2024,
						penalty_usd: 4200000,
						source_url: 'https://echo.epa.gov/example',
						source_name: 'echo',
						issues: ['env.pollution']
					}
				],
				owner: {
					entity_id: '22222222-2222-4222-8222-222222222222',
					slug: 'halvard-group',
					name: 'Halvard Group',
					values: 41,
					closeness: hasPol ? 14 : null,
					distance: hasPol ? 86 : null,
					economy: hasPol ? 38 : null,
					choices: hasPol ? -28 : null
				},
				candidates: [
					{
						entity_id: '33333333-3333-4333-8333-333333333333',
						slug: 'field-and-fern-roasters',
						name: 'Field & Fern Roasters',
						values: 87,
						closeness: hasPol ? 83 : null,
						distance: hasPol ? 17 : null,
						economy: hasPol ? -34 : null,
						choices: hasPol ? 46 : null
					}
				]
			});
		} else {
			prods.push({
				item_id: it.raw_input,
				label: ent.name,
				usage: it.usage || 'weekly',
				category: 'Phone',
				lineage: [
					{ entity_id: ent.id, slug: ent.slug, name: ent.name, kind: ent.kind },
					{ entity_id: '55555555-5555-4555-8555-555555555555', slug: 'lumen-devices', name: 'Lumen Devices', kind: 'company', relation: 'product_of' }
				],
				incidents: [],
				owner: {
					entity_id: '55555555-5555-4555-8555-555555555555',
					slug: 'lumen-devices',
					name: 'Lumen Devices',
					values: 63,
					closeness: hasPol ? 79 : null,
					distance: hasPol ? 21 : null,
					economy: hasPol ? -8 : null,
					choices: hasPol ? 18 : null
				},
				candidates: [
					{
						entity_id: '66666666-6666-4666-8666-666666666666',
						slug: 'northwind-mobile',
						name: 'Northwind Mobile',
						values: 72,
						closeness: hasPol ? 63 : null,
						distance: hasPol ? 37 : null,
						economy: hasPol ? -48 : null,
						choices: hasPol ? 8 : null
					}
				]
			});
		}
	}

	const steps = hasPol ? [0, 25, 50, 75, 100] : [0];
	const byBalance = {};
	for (const step of steps) {
		const p = step / 100;
		const fitOf = (c) => {
			if (!hasPol) return c.values;
			return Math.round((1 - p) * c.values + p * c.closeness);
		};
		const swaps = prods.map((pr) => {
			const best = pr.candidates[0];
			const oFit = fitOf(pr.owner);
			const bFit = fitOf(best);
			const gain = bFit - oFit;
			return {
				item_id: pr.item_id,
				product: pr.label,
				usage: pr.usage,
				category: pr.category,
				kind: gain >= 5 ? 'swap' : 'keep',
				owner_id: pr.owner.entity_id,
				owner_slug: pr.owner.slug,
				owner_name: pr.owner.name,
				owner_fit: oFit,
				owner_values: pr.owner.values,
				owner_closeness: pr.owner.closeness,
				best: best.entity_id,
				best_slug: best.slug,
				best_name: best.name,
				best_fit: bFit,
				best_values: best.values,
				best_closeness: best.closeness,
				gain,
				fit_basis: hasPol ? 'both' : 'values',
				others: []
			};
		});
		const avgFit = swaps.length
			? Math.round(swaps.reduce((s, x) => s + x.owner_fit, 0) / swaps.length)
			: null;
		const avgVal = prods.length
			? Math.round(prods.reduce((s, x) => s + x.owner.values, 0) / prods.length)
			: null;
		const avgPol =
			hasPol && prods.length
				? Math.round(prods.reduce((s, x) => s + x.owner.closeness, 0) / prods.length)
				: null;
		byBalance[String(step)] = {
			overall: { fit: avgFit, values: avgVal, closeness: avgPol },
			swaps,
			summary: [
				{
					text: swaps[0] && swaps[0].kind === 'swap'
						? `Your best swap: ${swaps[0].product}, from ${swaps[0].owner_name} (${swaps[0].owner_fit}) to ${swaps[0].best_name} (${swaps[0].best_fit}).`
						: 'Each of your products already fits you well.',
					refs: ['by_balance.0.swaps[0]']
				},
				{
					text: `Length: ${prof.length || 'short'} quiz.`,
					refs: ['length']
				}
			]
		};
	}

	return env({
		profile_id: prof.id,
		mode,
		effective_mode: mode,
		length: prof.length || 'short',
		updated_at: prof.updated_at,
		narrative_version: 3,
		balance: prof.fit_politics_weight ?? (hasPol ? 0.5 : 0),
		has_political_position: hasPol,
		you: me,
		issue_bars: [
			{ issue: 'env.pollution', label: 'Pollution', score: 34 },
			{ issue: 'consumer.product_safety', label: 'Product safety', score: 68 }
		],
		parent_concentration: [{ entity_id: '22222222-2222-4222-8222-222222222222', name: 'Halvard Group', share: 1 }],
		products: prods,
		unmatched: [],
		by_balance: byBalance
	});
}

function buildMap(prof) {
	const rep = buildReport(prof);
	const mapProducts = rep.products.map((p) => ({
		id: p.item_id,
		label: p.label,
		owner: p.owner.entity_id,
		alternatives: p.candidates.map((c) => c.entity_id)
	}));
	const mapCompanies = [];
	for (const p of rep.products) {
		mapCompanies.push({
			entity_id: p.owner.entity_id,
			slug: p.owner.slug,
			name: p.owner.name,
			kind: 'owner',
			product: p.label,
			economy: p.owner.economy,
			choices: p.owner.choices,
			distance: p.owner.distance,
			values: p.owner.values,
			placed: p.owner.economy != null && p.owner.choices != null
		});
		for (const c of p.candidates) {
			mapCompanies.push({
				entity_id: c.entity_id,
				slug: c.slug,
				name: c.name,
				kind: 'alternative',
				product: p.label,
				economy: c.economy,
				choices: c.choices,
				distance: c.distance,
				values: c.values,
				placed: c.economy != null && c.choices != null
			});
		}
	}
	return env({
		profile_id: rep.profile_id,
		mode: rep.effective_mode,
		has_political_position: rep.has_political_position,
		you: rep.you,
		products: mapProducts,
		companies: mapCompanies
	});
}

const server = http.createServer(async (req, res) => {
	const u = new URL(req.url, `http://127.0.0.1:${PORT}`);
	const p = u.pathname;

	if (req.method === 'GET' && p === '/v1/quiz') {
		return send(
			res,
			200,
			env({
				modes: ['values', 'politics', 'both'],
				values: { questions: QUIZ_VALUES, counts: { short: 5, medium: 8, long: 10 } },
				politics: { available: true, statements: QUIZ_POLITICS, counts: { short: 6, medium: 8, long: 8 } }
			})
		);
	}

	if (req.method === 'GET' && p === '/v1/featured_chains') {
		return send(
			res,
			200,
			env({
				chains: [
					{
						brand_id: '11111111-1111-4111-8111-111111111111',
						brand_slug: 'morningside-coffee',
						brand_name: 'Morningside Coffee',
						parent_id: '22222222-2222-4222-8222-222222222222',
						parent_slug: 'halvard-group',
						parent_name: 'Halvard Group',
						incident_count: 11,
						chain: [
							{ entity_id: '11111111-1111-4111-8111-111111111111', slug: 'morningside-coffee', name: 'Morningside Coffee', role: 'Brand', link: 'brand of' },
							{ entity_id: '22222222-2222-4222-8222-222222222222', slug: 'halvard-group', name: 'Halvard Group', role: 'Parent company' }
						]
					},
					{
						brand_id: '44444444-4444-4444-8444-444444444444',
						brand_slug: 'lumen-x2',
						brand_name: 'Lumen X2',
						parent_id: '55555555-5555-4555-8555-555555555555',
						parent_slug: 'lumen-devices',
						parent_name: 'Lumen Devices',
						incident_count: 6,
						chain: [
							{ entity_id: '44444444-4444-4444-8444-444444444444', slug: 'lumen-x2', name: 'Lumen X2', role: 'Brand', link: 'made by' },
							{ entity_id: '33333333-3333-4333-8333-333333333333', slug: 'field-and-fern-roasters', name: 'Lumen Mobile', role: 'Subsidiary', link: 'owned by' },
							{ entity_id: '66666666-6666-4666-8666-666666666666', slug: 'northwind-mobile', name: 'Lumen Holdings', role: 'Subsidiary', link: 'owned by' },
							{ entity_id: '55555555-5555-4555-8555-555555555555', slug: 'lumen-devices', name: 'Lumen Devices', role: 'Parent company' }
						]
					}
				]
			})
		);
	}

	if (req.method === 'GET' && p === '/v1/categories') {
		return send(
			res,
			200,
			env({
				categories: [
					{ code: 'coffee', name: 'Coffee', parent_code: null, entity_count: 2 },
					{ code: 'electronics', name: 'Phones', parent_code: null, entity_count: 1 },
					// Empty category: the quiz must not offer it at all.
					{ code: 'retail', name: 'Retail', parent_code: null, entity_count: 0 }
				]
			})
		);
	}

	// Browse by category tag. Keyed by code, not by searching the label.
	const catMatch = p.match(/^\/v1\/categories\/([^/]+)\/entities$/);
	if (req.method === 'GET' && catMatch) {
		const code = decodeURIComponent(catMatch[1]);
		const byCat = {
			coffee: ['Morningside Coffee', 'Field & Fern Roasters'],
			electronics: ['Lumen X2'],
			retail: []
		};
		const names = byCat[code] || [];
		const results = Object.values(ENTITIES)
			.filter((e) => names.includes(e.name))
			.map((e) => ({
				entity_id: e.id,
				slug: e.slug,
				kind: e.kind,
				name: e.name,
				country: e.country ?? null,
				match_confidence: 1
			}));
		return send(res, 200, env({ category: code, results }));
	}

	if (req.method === 'GET' && p === '/v1/politics/map') {
		const companies = [
			{ entity_id: '22222222-2222-4222-8222-222222222222', slug: 'halvard-group',
			  name: 'Halvard Group', kind: 'company', economy: 42, choices: -18,
			  economy_sd: 6, choices_sd: 7, recipients: 11, dollars_mapped: 1250000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '44444444-4444-4444-8444-444444444444', slug: 'lumen-devices',
			  name: 'Lumen Devices', kind: 'company', economy: -30, choices: 25,
			  economy_sd: 9, choices_sd: 8, recipients: 5, dollars_mapped: 310000,
			  cycle_from: 2024, cycle_to: 2026 },
			// 3-dot cluster around (-40, -30) for crowded tap-picker tests
			{ entity_id: '70000001-0000-4000-8000-000000000001', slug: 'cluster-alpha',
			  name: 'Cluster Alpha', kind: 'company', economy: -40, choices: -30,
			  economy_sd: 5, choices_sd: 5, recipients: 4, dollars_mapped: 180000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '70000002-0000-4000-8000-000000000002', slug: 'cluster-beta',
			  name: 'Cluster Beta', kind: 'company', economy: -39, choices: -30,
			  economy_sd: 5, choices_sd: 5, recipients: 3, dollars_mapped: 150000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '70000003-0000-4000-8000-000000000003', slug: 'cluster-gamma',
			  name: 'Cluster Gamma', kind: 'company', economy: -40, choices: -29,
			  economy_sd: 5, choices_sd: 5, recipients: 6, dollars_mapped: 210000,
			  cycle_from: 2024, cycle_to: 2026 },
			// 7-dot dense cluster around (40, 35) for >6 candidates "Zoom in here" tests
			{ entity_id: '80000001-0000-4000-8000-000000000001', slug: 'dense-one',
			  name: 'Dense One', kind: 'company', economy: 40, choices: 35,
			  economy_sd: 4, choices_sd: 4, recipients: 8, dollars_mapped: 400000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '80000002-0000-4000-8000-000000000002', slug: 'dense-two',
			  name: 'Dense Two', kind: 'company', economy: 40.5, choices: 35,
			  economy_sd: 4, choices_sd: 4, recipients: 7, dollars_mapped: 360000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '80000003-0000-4000-8000-000000000003', slug: 'dense-three',
			  name: 'Dense Three', kind: 'company', economy: 39.5, choices: 35,
			  economy_sd: 4, choices_sd: 4, recipients: 6, dollars_mapped: 320000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '80000004-0000-4000-8000-000000000004', slug: 'dense-four',
			  name: 'Dense Four', kind: 'company', economy: 40, choices: 35.5,
			  economy_sd: 4, choices_sd: 4, recipients: 5, dollars_mapped: 280000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '80000005-0000-4000-8000-000000000005', slug: 'dense-five',
			  name: 'Dense Five', kind: 'company', economy: 40, choices: 34.5,
			  economy_sd: 4, choices_sd: 4, recipients: 4, dollars_mapped: 240000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '80000006-0000-4000-8000-000000000006', slug: 'dense-six',
			  name: 'Dense Six', kind: 'company', economy: 40.5, choices: 35.5,
			  economy_sd: 4, choices_sd: 4, recipients: 3, dollars_mapped: 200000,
			  cycle_from: 2024, cycle_to: 2026 },
			{ entity_id: '80000007-0000-4000-8000-000000000007', slug: 'dense-seven',
			  name: 'Dense Seven', kind: 'company', economy: 39.5, choices: 34.5,
			  economy_sd: 4, choices_sd: 4, recipients: 2, dollars_mapped: 160000,
			  cycle_from: 2024, cycle_to: 2026 }
		];
		return send(res, 200, env({ companies, count: companies.length }));
	}

	if (req.method === 'GET' && p === '/v1/issues') {
		return send(
			res,
			200,
			env({
				issues: [
					{ code: 'env.pollution', name: 'Pollution', description: 'Air and water pollution', polarity: 'harm', covered_in_v1: true },
					{ code: 'consumer.product_safety', name: 'Product safety', description: 'Recalls', polarity: 'harm', covered_in_v1: true },
					{ code: 'animals.welfare', name: 'Animal welfare', description: 'Animals', polarity: 'harm', covered_in_v1: false }
				]
			})
		);
	}

	if (req.method === 'GET' && p === '/v1/meta/sources') {
		return send(
			res,
			200,
			env({
				stale_count: 0,
				sources: [
					{ name: 'echo', license: 'Public domain', attribution: 'US EPA ECHO', homepage_url: 'https://echo.epa.gov', last_success_at: '2026-12-07T00:00:00Z', stale: false, enabled: true },
					{ name: 'osha', license: 'Public domain', attribution: 'OSHA', homepage_url: 'https://osha.gov', last_success_at: '2026-12-07T00:00:00Z', stale: false, enabled: true },
					{ name: 'rollcall', license: 'CC BY 4.0', attribution: 'Voteview', homepage_url: 'https://voteview.com', last_success_at: '2026-12-07T00:00:00Z', stale: false, enabled: true }
				]
			})
		);
	}

	if (req.method === 'GET' && p === '/v1/search') {
		const q = (u.searchParams.get('q') || '').toLowerCase();
		const results = Object.values(ENTITIES)
			.filter((e) => !q || e.name.toLowerCase().includes(q) || q === 'coffee' || q === 'phones')
			.map((e) => ({ entity_id: e.id, slug: e.slug, kind: e.kind, name: e.name, country: e.country, match_confidence: 1 }));
		return send(res, 200, env({ query: q, normalized: q, results }));
	}

	// Entities (UUID or slug)
	const entMatch = p.match(/^\/v1\/entities\/([a-z0-9-]+)(\/.*)?$/);
	if (req.method === 'GET' && entMatch) {
		const rawId = entMatch[1];
		const sub = entMatch[2] || '';
		const ent = findEntity(rawId);
		if (!ent) return problem(res, 404, 'Not found', 'no such entity');
		const id = ent.id;
		if (sub === '') {
			const positiveSignals = ent.slug === 'halvard-group' ? [
				{ source: 'tri', metric: 'tri_total_releases_lbs', basis: 'metric', year: 2025, value: 100 },
				{ source: 'tri', metric: 'tri_total_releases_lbs', basis: 'metric', year: 2025, value: 200 },
				{ source: 'wikirate', metric: 'labor_rating', basis: 'rating', year: 2025, value: 3 },
				{ source: 'wikirate', metric: 'labor_rating', basis: 'rating', year: 2025, value: 4 }
			] : [];
			return send(res, 200, env({ entity: ent, identifiers: {}, categories: [], positive_signals: positiveSignals, ultimate_parent_id: ent.ultimate_parent_id }));
		}
		if (sub === '/lineage') {
			return send(res, 200, env({ entity_id: id, lineage: ent.lineage, minority_owners: [], ultimate_parent_id: ent.ultimate_parent_id, has_conflict: false }));
		}
		if (sub === '/subsidiaries') {
			return send(res, 200, env({ entity_id: id, depth: 1, subsidiaries: [], next_cursor: null }));
		}
		if (sub === '/explorer') {
			return send(
				res,
				200,
				env({
					entity_id: id,
					ultimate_parent_id: ent.ultimate_parent_id,
					since: '2017-01-01',
					years: [2017, 2018, 2019, 2020, 2021, 2022, 2023, 2024, 2025, 2026],
					stats: {
						incidents_10y: 3,
						incidents_all: 3,
						penalties_usd: 4200000,
						penalized_incidents: 1,
						most_common: {
							issue: 'env.pollution',
							count: 3,
							top_company: { id: '33333333-3333-4333-8333-333333333333', name: 'Ridgeway Logistics', count: 2, share: 0.67 }
						},
						most_recent: {
							id: '99999999-9999-4999-8999-999999999991',
							announced_on: '2026-08-01',
							title: 'Cleanup order at a fuel station',
							raw_title: 'EPA enforcement: RIDGEWAY TRUCK STOP AOC',
							issues: ['env.pollution'],
							company: { id: '33333333-3333-4333-8333-333333333333', name: 'Ridgeway Logistics' }
						}
					},
					companies: [
						{ id: '33333333-3333-4333-8333-333333333333', name: 'Ridgeway Logistics', kind: 'company', is_self: false, depth: 1, parent_id: id, parent_name: ent.name, description: 'truck stops and rail', industry_code: null, brand_count: 12, acquired_on: null, incidents_10y: 2 },
						{ id, name: ent.name, kind: 'company', is_self: true, depth: 0, parent_id: null, parent_name: null, description: null, industry_code: null, brand_count: 214, acquired_on: null, incidents_10y: 1 }
					],
					company_count: 2,
					subsidiary_count: 1,
					brand_count: 214,
					issues: [{ issue: 'env.pollution', years: [0, 0, 0, 0, 0, 0, 0, 1, 0, 2], count_10y: 3, count_all: 3 }],
					data_updated: '2026-12-08T00:00:00Z'
				})
			);
		}
		if (sub === '/incidents') {
			const ridgeway = { id: '33333333-3333-4333-8333-333333333333', name: 'Ridgeway Logistics' };
			const all = [
				{
					id: '99999999-9999-4999-8999-999999999991',
					title: 'EPA enforcement: RIDGEWAY TRUCK STOP AOC',
					plain_title: 'Cleanup order at a fuel station',
					raw_title: 'EPA enforcement: RIDGEWAY TRUCK STOP AOC',
					incident_type: 'epa.cleanup',
					group_key: ridgeway.id + '|env.pollution|epa.cleanup',
					group_entity: ridgeway,
					summary: 'EPA ordered cleanup of leaking fuel tanks.',
					status: 'adjudicated',
					severity: 2,
					announced_on: '2026-08-01',
					penalty_usd: null,
					agency: 'EPA',
					source: 'echo',
					issues: ['env.pollution'],
					evidence: [{ url: 'https://echo.epa.gov/example1', quote: 'EPA', quote_verified: true }],
					points: { total: 1, severity_points: 2, status_multiplier: 1, recency_factor: 1, rollup_weight: 0.8 }
				},
				{
					id: '99999999-9999-4999-8999-999999999992',
					title: 'EPA enforcement: RIDGEWAY RAIL YARD AOC',
					plain_title: 'Cleanup order at a rail yard',
					raw_title: 'EPA enforcement: RIDGEWAY RAIL YARD AOC',
					incident_type: 'epa.cleanup',
					group_key: ridgeway.id + '|env.pollution|epa.cleanup',
					group_entity: ridgeway,
					summary: 'Soil contamination from fuel storage.',
					status: 'charged',
					severity: 2,
					announced_on: '2026-02-01',
					penalty_usd: null,
					agency: 'EPA',
					source: 'echo',
					issues: ['env.pollution'],
					evidence: [{ url: 'https://echo.epa.gov/example2', quote: 'EPA', quote_verified: true }],
					points: { total: 1, severity_points: 2, status_multiplier: 1, recency_factor: 1, rollup_weight: 0.8 }
				},
				{
					id: '99999999-9999-4999-8999-999999999999',
					title: 'EPA enforcement: HALVARD FOODS WWTP',
					plain_title: 'Water pollution violation at a food plant',
					raw_title: 'EPA enforcement: HALVARD FOODS WWTP',
					incident_type: 'epa.water',
					group_key: id + '|env.pollution|epa.water',
					group_entity: { id, name: ent.name },
					summary: 'EPA enforcement action',
					status: 'settled',
					severity: 3,
					announced_on: '2024-03-01',
					penalty_usd: 4200000,
					agency: 'EPA',
					source: 'echo',
					issues: ['env.pollution'],
					evidence: [{ url: 'https://echo.epa.gov/example', quote: 'EPA', quote_verified: true }],
					points: { total: 4, severity_points: 6, status_multiplier: 0.75, recency_factor: 0.85, rollup_weight: 1 }
				}
			];
			const company = u.searchParams.get('company');
			let list = company ? all.filter((i) => i.group_entity.id === company) : all;
			if (u.searchParams.get('sort') === 'penalty') {
				list = [...list].sort((a, b) => (b.penalty_usd || 0) - (a.penalty_usd || 0));
			}
			const years = {};
			for (const i of list) years[i.announced_on.slice(0, 4)] = (years[i.announced_on.slice(0, 4)] || 0) + 1;
			return send(
				res,
				200,
				env({
					entity_id: id,
					scope: 'group',
					window: u.searchParams.get('window') || 'all',
					sort: u.searchParams.get('sort') || 'newest',
					incidents: list.filter((i) => !u.searchParams.has('year') || i.announced_on.startsWith(u.searchParams.get('year'))),
					next_cursor: null,
					total: list.length,
					total_all: all.length,
					year_counts: Object.entries(years)
						.map(([year, count]) => ({ year: Number(year), count }))
						.sort((a, b) => b.year - a.year)
				})
			);
		}
		if (sub === '/scores') {
			return send(
				res,
				200,
				env({
					entity_id: id,
					ultimate_parent_id: ent.ultimate_parent_id,
					own_scores: [],
					group_scores: [
						{ issue: 'env.pollution', score: 31, coverage: 'good', incident_count: 4 },
						{ issue: 'consumer.product_safety', score: 82, coverage: 'good', incident_count: 0 },
						{ issue: 'animals.welfare', score: null, coverage: 'none', incident_count: 0 }
					]
				})
			);
		}
		if (sub === '/political') {
			return send(
				res,
				200,
				env({
					entity_id: id,
					ultimate_parent_id: ent.ultimate_parent_id,
					flows: [],
					summary: { cycle: 2026, total_usd: 100000, by_party: { REP: 60000, DEM: 40000 }, lobbying_total_usd: 50000, to_opposed_parties_share: null }
				})
			);
		}
	}

	// Profiles
	if (req.method === 'POST' && p === '/v1/profiles') {
		const body = await readJson(req);
		const id = crypto.randomUUID();
		const edit_token = crypto.randomBytes(24).toString('base64url');
		const now = new Date().toISOString();
		const prof = {
			id,
			edit_token,
			created_at: now,
			updated_at: now,
			mode: body.mode || 'values',
			length: body.length || 'short',
			values_answers: body.values_answers || {},
			politics_answers: body.politics_answers || {},
			fit_politics_weight: body.fit_politics_weight ?? (body.mode === 'both' ? 0.5 : 0),
			issue_weights: body.issue_weights || {},
						items: body.items || []
		};
		profiles.set(id, prof);
		return send(res, 201, env({ profile: prof, edit_token, unresolved_items: [] }));
	}

	const profMatch = p.match(/^\/v1\/profiles\/([0-9a-f-]+)(\/.*)?$/);
	if (profMatch) {
		const id = profMatch[1];
		const sub = profMatch[2] || '';
		const prof = profiles.get(id);
		if (!prof) return problem(res, 404, 'Not found', 'no such profile');

		if (req.method === 'GET' && sub === '/report') {
			return send(res, 200, buildReport(prof));
		}
		if (req.method === 'GET' && sub === '/map') {
			// The fixtures return a hand-written payload so the placed/unplaced split is
			// exact, rather than depending on how buildReport happens to score things.
			if (id === FIXTURE_PLACED || id === FIXTURE_EMPTY || id === FIXTURE_CROWDED_YOU) {
				const placed = id === FIXTURE_PLACED || id === FIXTURE_CROWDED_YOU;
				const youCoord =
					id === FIXTURE_CROWDED_YOU
						? { economy: -39.5, choices: -29.5, answered_economy: 2, answered_choices: 2 }
						: { economy: 8, choices: -6, answered_economy: 2, answered_choices: 2 };
				return send(
					res,
					200,
					env({
						profile_id: id,
						mode: 'both',
						has_political_position: true,
						you: youCoord,
						products: [
							{
								id: 'p1',
								label: placed ? 'Morningside Coffee' : 'Lumen X2',
								owner: placed
									? '22222222-2222-4222-8222-222222222222'
									: '66666666-6666-4666-8666-666666666666',
								alternatives: []
							}
						],
						companies: [
							{
								entity_id: placed
									? '22222222-2222-4222-8222-222222222222'
									: '66666666-6666-4666-8666-666666666666',
								slug: placed ? 'halvard-group' : 'northwind-mobile',
								name: placed ? 'Halvard Group' : 'Northwind Mobile',
								kind: 'owner',
								product: placed ? 'Morningside Coffee' : 'Lumen X2',
								economy: placed ? 42 : null,
								choices: placed ? -18 : null,
								distance: placed ? 12 : null,
								values: 70,
								placed
							}
						]
					})
				);
			}
			return send(res, 200, buildMap(prof));
		}
		if (sub === '') {
			const tok = req.headers['x-edit-token'];
			if (!tok || tok !== prof.edit_token) {
				return problem(res, 403, 'Forbidden', 'invalid edit token');
			}
			if (req.method === 'GET') {
				return send(res, 200, env({ profile: prof }));
			}
			if (req.method === 'PATCH') {
				const body = await readJson(req);
				if (body.mode) prof.mode = body.mode;
				if (body.length) prof.length = body.length;
				if (body.values_answers) prof.values_answers = body.values_answers;
				if (body.politics_answers) prof.politics_answers = body.politics_answers;
				if (body.fit_politics_weight !== undefined) prof.fit_politics_weight = body.fit_politics_weight;
				if (body.items) prof.items = body.items;
				prof.updated_at = new Date().toISOString();
				return send(res, 200, env({ profile: prof, unresolved_items: [] }));
			}
			if (req.method === 'DELETE') {
				profiles.delete(id);
				res.writeHead(204);
				return res.end();
			}
		}
	}

	if (req.method === 'POST' && p === '/v1/feedback') {
		const body = await readJson(req);
		return send(res, 201, env({ id: 1, status: 'open', target_kind: body.target_kind, target_id: body.target_id, created_at: new Date().toISOString() }));
	}

	return problem(res, 404, 'Not found', `unhandled ${req.method} ${p}`);
});

server.listen(PORT, '127.0.0.1', () => {
	console.log(`mock-api listening on http://127.0.0.1:${PORT}`);
});
