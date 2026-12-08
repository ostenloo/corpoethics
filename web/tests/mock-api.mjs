// Minimal in-memory HTTP mock matching api/openapi.yaml for Playwright E2E tests.
import http from 'node:http';
import crypto from 'node:crypto';

const PORT = Number(process.env.MOCK_API_PORT || 4188);
const ADMIN_TOKEN = process.env.ADMIN_TOKEN || 'e2e-secret';

const ENTITY_COFFEE = '11111111-1111-4111-8111-111111111111';
const ENTITY_PARENT = '22222222-2222-4222-8222-222222222222';
const ENTITY_ALT = '33333333-3333-4333-8333-333333333333';
const INCIDENT_1 = '44444444-4444-4444-8444-444444444444';

const profiles = new Map();
const reviewQueue = [
	{
		id: 1,
		kind: 'party_match',
		subject: {
			incident_id: INCIDENT_1,
			raw_name: 'HALVARD FOODS PROCESSING LLC DBA MORNINGSIDE ROASTERY',
			norm: 'halvard foods processing dba morningside roastery',
			source: 'OSHA inspection · Mar 2025',
			country: 'US',
			naics: '311920'
		},
		candidates: [
			{
				entity_id: ENTITY_PARENT,
				name: 'Halvard Group',
				kind: 'company',
				country: 'US',
				match_confidence: 0.81
			}
		],
		status: 'open',
		created_at: '2026-12-08T00:00:00Z'
	}
];
let nextReviewId = 2;
let decidedCount = 0;

function envWrap(payload) {
	return {
		as_of: '2026-12-08T00:00:00Z',
		scoring_version: '2026.12.1',
		attribution: [
			{ source: 'echo', license: 'Public Domain', text: 'EPA ECHO' },
			{ source: 'wikidata', license: 'CC0-1.0', text: 'Wikidata' }
		],
		...payload
	};
}

function sendJSON(res, code, data) {
	const raw = JSON.stringify(data);
	res.writeHead(code, { 'Content-Type': 'application/json' });
	res.end(raw);
}

function readBody(req) {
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
	const weights = prof.issue_weights || {};
	const hasAnimal = (weights['animals.welfare'] || 0) > 0;
	const hasPollution = (weights['env.pollution'] || 0) > 0;
	const isDealbreaker = (prof.dealbreakers || []).includes('env.pollution');

	const byIssue = [];
	if (hasPollution) {
		byIssue.push({ issue: 'env.pollution', weight: weights['env.pollution'], score: 34, uncovered_items: 0 });
	}
	if ((weights['labor.worker_safety'] || 0) > 0) {
		byIssue.push({ issue: 'labor.worker_safety', weight: weights['labor.worker_safety'], score: 71, uncovered_items: 0 });
	}
	if (hasAnimal) {
		byIssue.push({ issue: 'animals.welfare', weight: weights['animals.welfare'], score: null, uncovered_items: 1 });
	}

	const overallScore = hasPollution ? 58 : 74;
	const band = overallScore >= 75 ? 'Aligned' : 'Mixed alignment';

	return envWrap({
		profile_id: prof.id,
		summary: {
			profile_type: hasPollution ? 'Earth Keeper' : 'Balanced',
			alignment_band: band,
			sentences: [
				{
					text: `Your products line up with your values on ${hasPollution ? 1 : 2} of the ${byIssue.length || 1} issues you care about.`,
					refs: ['overall.issues_ok', 'overall.issues_total']
				},
				...(hasAnimal
					? [
							{
								text: "We don't have enough data on animal welfare yet, so it isn't counted.",
								refs: ['items[].by_issue']
							}
						]
					: [])
			],
			politics_line: prof.political_prefs?.oppose_parties?.length
				? {
						text: 'In 2026, 62% of PAC money from your companies went to Republican candidates.',
						refs: ['items[].political']
					}
				: null,
			narrative_version: '2026.12.1'
		},
		best_swaps: [
			{ product: 'Morningside Coffee', alternative: 'Field & Fern Roasters', score_gain: 9 }
		],
		overall: {
			personal_score: overallScore,
			usage_weighted: true,
			uncovered_weight_share: hasAnimal ? 0.25 : 0,
			dealbreaker_hits: isDealbreaker ? 1 : 0,
			issues_ok: 1,
			issues_total: byIssue.length || 1,
			parent_concentration: [{ name: 'Halvard Group', share: 1 }],
			by_issue: byIssue
		},
		items: (prof.items || []).map((it) => {
			if (!it.entity_id) {
				return { raw_input: it.raw_input, entity: null, unresolved: true };
			}
			return {
				raw_input: it.raw_input,
				usage: it.usage || 'daily',
				entity: { id: ENTITY_COFFEE, name: 'Morningside Coffee', kind: 'brand', country: 'US' },
				lineage: [
					{ depth: 0, id: ENTITY_COFFEE, name: 'Morningside Coffee', kind: 'brand', relation: 'brand_of', sources: ['wikidata'], conflict: false },
					{ depth: 1, id: ENTITY_PARENT, name: 'Halvard Group', kind: 'company', relation: 'subsidiary', sources: ['sec'], conflict: false }
				],
				group_scores: [],
				own_scores: [],
				personal_score: overallScore,
				uncovered_weight_share: hasAnimal ? 0.25 : 0,
				by_issue: byIssue.map((b) => ({
					issue: b.issue,
					score: b.score,
					weight: b.weight,
					coverage: b.score === null ? 'none' : 'good'
				})),
				dealbreaker: isDealbreaker,
				dealbreaker_issues: isDealbreaker ? ['env.pollution'] : [],
				top_incidents: [
					{
						id: INCIDENT_1,
						title: 'Wastewater discharge violations at 3 plants',
						summary: 'EPA enforcement settlement over industrial discharge.',
						status: 'settled',
						severity: 4,
						announced_on: '2024-03-15',
						penalty_usd: 4200000,
						agency: 'EPA',
						source: 'echo',
						issues: ['env.pollution'],
						evidence: [
							{
								url: 'https://echo.epa.gov/example-case',
								quote: 'Penalty $4.2M for wastewater discharge violations.',
								quote_verified: true
							}
						],
						points: { total: 24, severity_points: 27, status_multiplier: 0.9, recency_factor: 0.99, rollup_weight: 1 }
					}
				],
				political: {
					cycle: 2026,
					total_usd: 250000,
					by_party: { REP: 155000, DEM: 95000 },
					to_opposed_parties_share: prof.political_prefs?.oppose_parties?.length ? 0.62 : null
				},
				positive_signals: [],
				alternatives: [
					{
						entity: { id: ENTITY_ALT, name: 'Field & Fern Roasters', kind: 'brand', country: 'US' },
						personal_score: 84,
						reason: 'Fewer pollution cases on record',
						positive_signals: []
					}
				]
			};
		})
	});
}

const server = http.createServer(async (req, res) => {
	const u = new URL(req.url, `http://127.0.0.1:${PORT}`);
	const path = u.pathname;
	const method = req.method;

	if (path === '/v1/issues' && method === 'GET') {
		return sendJSON(
			res,
			200,
			envWrap({
				issues: [
					{ code: 'labor', name: 'Labor', parent_code: null, description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'labor.worker_safety', name: 'Worker safety', parent_code: 'labor', description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'labor.wage_theft', name: 'Wage theft', parent_code: 'labor', description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'env', name: 'Environment', parent_code: null, description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'env.pollution', name: 'Pollution', parent_code: 'env', description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'consumer', name: 'Consumers', parent_code: null, description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'consumer.product_safety', name: 'Product safety', parent_code: 'consumer', description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'gov', name: 'Governance', parent_code: null, description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'gov.antitrust', name: 'Antitrust', parent_code: 'gov', description: '', polarity: 'harm', covered_in_v1: true },
					{ code: 'hr', name: 'Human rights', parent_code: null, description: '', polarity: 'harm', covered_in_v1: false },
					{ code: 'hr.supply_chain_abuse', name: 'Supply-chain abuse', parent_code: 'hr', description: '', polarity: 'harm', covered_in_v1: false },
					{ code: 'animals', name: 'Animals', parent_code: null, description: '', polarity: 'harm', covered_in_v1: false },
					{ code: 'animals.welfare', name: 'Animal welfare', parent_code: 'animals', description: '', polarity: 'harm', covered_in_v1: false }
				]
			})
		);
	}

	if (path === '/v1/categories' && method === 'GET') {
		return sendJSON(
			res,
			200,
			envWrap({
				categories: [
					{ code: 'coffee', name: 'Coffee', parent_code: 'food' },
					{ code: 'phone', name: 'Phone', parent_code: 'tech' },
					{ code: 'bank', name: 'Bank', parent_code: 'finance' }
				]
			})
		);
	}

	if (path === '/v1/meta/coverage' && method === 'GET') {
		return sendJSON(
			res,
			200,
			envWrap({
				ultimate_parents_with_good_coverage: {
					'env.pollution': 1200,
					'labor.worker_safety': 900,
					'consumer.product_safety': 800,
					'gov.antitrust': 600
				}
			})
		);
	}

	if (path === '/v1/meta/sources' && method === 'GET') {
		return sendJSON(
			res,
			200,
			envWrap({
				stale_count: 0,
				sources: [
					{
						name: 'echo',
						license: 'Public Domain',
						attribution: 'EPA ECHO',
						homepage_url: 'https://echo.epa.gov',
						schedule_cron: '0 3 * * 0',
						max_staleness: '168h',
						phase: 1,
						enabled: true,
						last_success_at: '2026-12-07T04:00:00Z',
						stale: false,
						counts: { incidents: 136453, ownership_edges: 0, political_flows: 0, ratings: 0 }
					}
				]
			})
		);
	}

	if (path === '/v1/search' && method === 'GET') {
		const q = (u.searchParams.get('q') || '').toLowerCase();
		const all = [
			{ entity_id: ENTITY_COFFEE, kind: 'brand', name: 'Morningside Coffee', country: 'US', match_confidence: 1.0 },
			{ entity_id: ENTITY_PARENT, kind: 'company', name: 'Halvard Group', country: 'US', match_confidence: 0.95 },
			{ entity_id: ENTITY_ALT, kind: 'brand', name: 'Field & Fern Roasters', country: 'US', match_confidence: 0.9 }
		];
		const results = all.filter((x) => x.name.toLowerCase().includes(q));
		return sendJSON(res, 200, envWrap({ query: q, results }));
	}

	if (path.startsWith('/v1/entities/') && method === 'GET') {
		const rest = path.slice('/v1/entities/'.length).split('/');
		const id = rest[0];
		const sub = rest[1] || '';
		if (sub === '') {
			return sendJSON(
				res,
				200,
				envWrap({
					entity: {
						id,
						kind: id === ENTITY_PARENT ? 'company' : 'brand',
						name: id === ENTITY_PARENT ? 'Halvard Group' : 'Morningside Coffee',
						country: 'US',
						is_public: true,
						revenue_usd: 14500000000,
						industry_code: '311920'
					},
					identifiers: {},
					categories: [{ code: 'coffee', name: 'Coffee' }],
					positive_signals: [],
					ultimate_parent_id: ENTITY_PARENT
				})
			);
		}
		if (sub === 'lineage') {
			return sendJSON(
				res,
				200,
				envWrap({
					entity_id: id,
					lineage: [
						{ depth: 0, id: ENTITY_COFFEE, name: 'Morningside Coffee', kind: 'brand', relation: 'brand_of', sources: ['wikidata'], conflict: false },
						{ depth: 1, id: ENTITY_PARENT, name: 'Halvard Group', kind: 'company', relation: 'subsidiary', sources: ['sec'], conflict: false }
					],
					minority_owners: [],
					ultimate_parent_id: ENTITY_PARENT,
					has_conflict: false
				})
			);
		}
		if (sub === 'subsidiaries') {
			return sendJSON(
				res,
				200,
				envWrap({
					entity_id: id,
					depth: 12,
					subsidiaries: [{ id: ENTITY_COFFEE, name: 'Morningside Coffee', kind: 'brand', depth: 1 }],
					next_cursor: null
				})
			);
		}
		if (sub === 'incidents') {
			return sendJSON(
				res,
				200,
				envWrap({
					entity_id: id,
					scope: u.searchParams.get('scope') || 'group',
					incidents: [
						{
							id: INCIDENT_1,
							title: 'Wastewater discharge violations at 3 plants',
							summary: 'EPA enforcement settlement.',
							status: 'settled',
							severity: 4,
							announced_on: '2024-03-15',
							penalty_usd: 4200000,
							agency: 'EPA',
							source: 'echo',
							issues: ['env.pollution'],
							parties: [{ raw_name: 'Halvard Foods', role: 'respondent', match_status: 'confirmed' }],
							evidence: [{ url: 'https://echo.epa.gov/example-case', quote: 'Penalty $4.2M', quote_verified: true }],
							points: { total: 24, severity_points: 27, status_multiplier: 0.9, recency_factor: 0.99, rollup_weight: 1 }
						}
					],
					next_cursor: null
				})
			);
		}
		if (sub === 'scores') {
			return sendJSON(
				res,
				200,
				envWrap({
					entity_id: id,
					ultimate_parent_id: ENTITY_PARENT,
					own_scores: [],
					group_scores: [
						{ issue: 'env.pollution', score: 34, coverage: 'good', incident_count: 11 },
						{ issue: 'animals.welfare', score: null, coverage: 'none', incident_count: 0 }
					]
				})
			);
		}
		if (sub === 'political') {
			return sendJSON(
				res,
				200,
				envWrap({
					entity_id: id,
					ultimate_parent_id: ENTITY_PARENT,
					flows: [],
					summary: { cycle: 2026, total_usd: 250000, by_party: { REP: 155000, DEM: 95000 }, lobbying_by_issue: {}, to_opposed_parties_share: null }
				})
			);
		}
	}

	if (path === '/v1/profiles' && method === 'POST') {
		const body = await readBody(req);
		const id = crypto.randomUUID();
		const prof = { id, created_at: new Date().toISOString(), updated_at: new Date().toISOString(), ...body };
		profiles.set(id, prof);
		return sendJSON(res, 201, envWrap({ profile: prof, unresolved_items: [] }));
	}

	if (path.startsWith('/v1/profiles/')) {
		const rest = path.slice('/v1/profiles/'.length).split('/');
		const id = rest[0];
		const sub = rest[1] || '';
		const prof = profiles.get(id);
		if (!prof) {
			return sendJSON(res, 404, { type: 'about:blank', title: 'Not found', status: 404, detail: 'no such profile' });
		}
		if (method === 'GET' && sub === '') {
			return sendJSON(res, 200, envWrap({ profile: prof }));
		}
		if (method === 'GET' && sub === 'report') {
			return sendJSON(res, 200, buildReport(prof));
		}
		if (method === 'PATCH' && sub === '') {
			const body = await readBody(req);
			Object.assign(prof, body, { updated_at: new Date().toISOString() });
			profiles.set(id, prof);
			return sendJSON(res, 200, envWrap({ profile: prof, unresolved_items: [] }));
		}
		if (method === 'DELETE' && sub === '') {
			profiles.delete(id);
			res.writeHead(204);
			return res.end();
		}
	}

	if (path === '/v1/feedback' && method === 'POST') {
		const body = await readBody(req);
		const id = nextReviewId++;
		reviewQueue.push({
			id,
			kind: 'feedback',
			subject: { feedback_id: id, ...body },
			status: 'open',
			created_at: new Date().toISOString()
		});
		return sendJSON(res, 201, envWrap({ id, status: 'open', target_kind: body.target_kind, target_id: body.target_id }));
	}

	if (path.startsWith('/v1/admin/')) {
		if (req.headers.authorization !== `Bearer ${ADMIN_TOKEN}`) {
			return sendJSON(res, 401, { type: 'about:blank', title: 'Unauthorized', status: 401 });
		}
		if (path === '/v1/admin/review' && method === 'GET') {
			const kind = u.searchParams.get('kind');
			const open = reviewQueue.filter((it) => it.status === 'open');
			const openByKind = {};
			for (const it of open) openByKind[it.kind] = (openByKind[it.kind] || 0) + 1;
			const items = kind ? open.filter((it) => it.kind === kind) : open;
			return sendJSON(res, 200, envWrap({ items, next_cursor: null, open_by_kind: openByKind, decided_last_hour: decidedCount }));
		}
		if (path.startsWith('/v1/admin/review/') && method === 'POST') {
			const id = Number(path.split('/').pop());
			const item = reviewQueue.find((x) => x.id === id);
			if (!item) return sendJSON(res, 404, { type: 'about:blank', title: 'Not found', status: 404 });
			const body = await readBody(req);
			item.status = body.action === 'skip' ? 'skipped' : 'resolved';
			decidedCount++;
			return sendJSON(res, 200, envWrap({ id, status: item.status, decision: body }));
		}
		if (path === '/v1/admin/unresolved' && method === 'GET') {
			return sendJSON(res, 200, envWrap({ items: [] }));
		}
		if (path === '/v1/admin/llm' && method === 'GET') {
			return sendJSON(
				res,
				200,
				envWrap({
					enabled: false,
					paused: false,
					hosted_spend_usd_month: 0,
					hosted_max_usd_per_month: 0,
					local_tokens_today: 0,
					local_max_tokens_per_day: 0,
					queue_depth: 0
				})
			);
		}
	}

	sendJSON(res, 404, { type: 'about:blank', title: 'Not found', status: 404, detail: `no mock route for ${method} ${path}` });
});

server.listen(PORT, '127.0.0.1', () => {
	console.log(`mock-api listening on http://127.0.0.1:${PORT}`);
});
