// Formatting helpers shared across report, explorer, quiz, and admin views.

export function scoreTone(score: number | null | undefined): 'low' | 'mid' | 'high' | 'none' {
	if (score === null || score === undefined || Number.isNaN(score)) return 'none';
	if (score < 50) return 'low';
	if (score < 70) return 'mid';
	return 'high';
}

export function statusMeta(status: string): { label: string; tone: 'warn' | 'danger' | 'neutral' } {
	switch (status) {
		case 'settled':
			return { label: 'Settled', tone: 'warn' };
		case 'adjudicated':
			return { label: 'Found liable', tone: 'danger' };
		case 'admitted':
			return { label: 'Pleaded guilty', tone: 'danger' };
		case 'charged':
			return { label: 'Charged', tone: 'neutral' };
		case 'allegation':
			return { label: 'Alleged', tone: 'neutral' };
		case 'dismissed':
			return { label: 'Dismissed', tone: 'neutral' };
		case 'overturned':
			return { label: 'Overturned', tone: 'neutral' };
		default:
			return { label: status, tone: 'neutral' };
	}
}

export function formatUSD(amount: number | null | undefined): string {
	if (amount === null || amount === undefined) return '—';
	const abs = Math.abs(amount);
	if (abs >= 1e9) return `$${(amount / 1e9).toFixed(1)}B`;
	if (abs >= 1e6) return `$${(amount / 1e6).toFixed(1)}M`;
	if (abs >= 1e3) return `$${Math.round(amount / 1e3)}K`;
	return `$${Math.round(amount).toLocaleString('en-US')}`;
}

export function formatShortDate(iso: string | null | undefined): string {
	if (!iso) return '—';
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return iso;
	return d.toLocaleDateString('en-US', { month: 'short', year: 'numeric', timeZone: 'UTC' });
}

export function formatFullDate(iso: string | null | undefined): string {
	if (!iso) return '—';
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return iso;
	return d.toLocaleDateString('en-US', {
		month: 'short',
		day: 'numeric',
		year: 'numeric',
		timeZone: 'UTC'
	});
}

export function formatUsage(usage: string | null | undefined): string {
	switch (usage) {
		case 'daily':
			return 'Daily';
		case 'weekly':
			return 'Weekly';
		case 'monthly':
			return 'Monthly';
		case 'rarely':
			return 'Rarely';
		default:
			return 'Weekly';
	}
}

export function humanizeIssue(code: string): string {
	const map: Record<string, string> = {
		'labor.wage_theft': 'Wage theft',
		'labor.worker_safety': 'Worker safety',
		'labor.forced_child_labor': 'Forced & child labor',
		'labor.discrimination': 'Discrimination',
		'labor.union_busting': 'Union busting',
		'env.pollution': 'Pollution',
		'env.climate': 'Climate',
		'env.deforestation_biodiversity': 'Deforestation & biodiversity',
		'consumer.product_safety': 'Product safety',
		'consumer.fraud_deception': 'Fraud & deception',
		'consumer.privacy_data': 'Privacy & data',
		'consumer.predatory_finance': 'Predatory finance',
		'gov.bribery_corruption': 'Bribery & corruption',
		'gov.antitrust': 'Antitrust',
		'gov.tax_avoidance': 'Tax avoidance',
		'gov.securities_fraud': 'Securities fraud',
		'hr.supply_chain_abuse': 'Supply-chain abuse',
		'hr.conflict_sanctions': 'Conflict & sanctions',
		'animals.welfare': 'Animal welfare',
		'politics.party_contributions': 'Political contributions',
		'politics.lobbying': 'Lobbying'
	};
	if (map[code]) return map[code];
	const tail = code.includes('.') ? code.split('.').slice(1).join(' ') : code;
	return tail.replace(/_/g, ' ').replace(/^\w/, (c) => c.toUpperCase());
}

export function humanizeSource(name: string): string {
	const map: Record<string, string> = {
		echo: 'EPA ECHO',
		ghgrp: 'EPA GHGRP',
		osha: 'OSHA',
		whd: 'DOL Wage and Hour',
		openfda: 'openFDA',
		cpr: 'Corporate Prosecution Registry',
		fec: 'FEC',
		lda: 'Senate LDA',
		sec: 'SEC EDGAR',
		wikidata: 'Wikidata',
		off: 'Open Food Facts',
		gleif: 'GLEIF',
		cpsc: 'CPSC',
		nhtsa: 'NHTSA',
		hhs_ocr: 'HHS OCR',
		bcorp: 'B Corp',
		nlrb: 'NLRB',
		opensanctions: 'OpenSanctions',
		wikirate: 'Wikirate',
		wikipedia: 'Wikipedia',
		agency_pr: 'Agency press releases',
		violation_tracker: 'Violation Tracker',
		rollcall: 'Congressional roll-call votes'
	};
	return map[name] ?? name;
}

export const formatDate = formatFullDate;
export const formatMoney = formatUSD;

export function sourceCoverageText(name: string): string {
	const map: Record<string, string> = {
		echo: 'Environmental enforcement cases',
		ghgrp: 'Facility greenhouse gas emissions by parent company',
		osha: 'Workplace safety inspections and violations',
		whd: 'Wage theft and child labor cases',
		openfda: 'Food, drug and device recalls',
		cpr: 'Federal corporate criminal cases since 1990',
		fec: 'Corporate PAC contributions',
		lda: 'Federal lobbying disclosures',
		sec: 'Subsidiary lists from annual reports (EX-21)',
		wikidata: 'Companies, brands and ownership',
		off: 'Grocery brands, categories and barcodes',
		gleif: 'Global legal entity ownership (LEI Level 2)',
		cpsc: 'Consumer product safety recalls',
		nhtsa: 'Vehicle safety recalls',
		hhs_ocr: 'HIPAA health-data breaches affecting 500+ people',
		bcorp: 'B Corp certification status',
		nlrb: 'Unfair labor practice cases',
		opensanctions: 'Sanctions and watchlists',
		wikirate: 'Supply-chain and climate benchmarks',
		wikipedia: 'Sourced controversy sections',
		agency_pr: 'DOJ, FTC, SEC, CFPB, and EEOC press releases',
		violation_tracker: 'Cross-agency civil and criminal enforcement'
	};
	return map[name] ?? 'Public corporate records';
}

export function formatKind(kind: string | null | undefined): string {
	if (!kind) return 'Entity';
	return kind.charAt(0).toUpperCase() + kind.slice(1);
}

// NAICS labels for the company page's fact row. Entities carry NAICS codes of two to
// six digits; the most specific prefix we have a plain name for wins.
const NAICS_LABELS: Record<string, string> = {
	'11': 'Farming, forestry and fishing',
	'21': 'Mining, oil and gas',
	'211': 'Oil and gas',
	'212': 'Mining',
	'22': 'Utilities',
	'23': 'Construction',
	'31': 'Manufacturing',
	'32': 'Manufacturing',
	'33': 'Manufacturing',
	'311': 'Food',
	'312': 'Beverages and tobacco',
	'313': 'Textiles',
	'315': 'Clothing',
	'322': 'Paper and packaging',
	'324': 'Oil refining',
	'325': 'Chemicals',
	'3254': 'Pharmaceuticals',
	'3256': 'Soap, cleaning and cosmetics',
	'326': 'Plastics and rubber',
	'331': 'Metals',
	'333': 'Machinery',
	'334': 'Computers and electronics',
	'3341': 'Computer hardware',
	'3344': 'Semiconductors',
	'335': 'Electrical equipment and appliances',
	'336': 'Vehicles and transport equipment',
	'3361': 'Motor vehicles',
	'3364': 'Aerospace',
	'339': 'Medical devices and other goods',
	'42': 'Wholesale trade',
	'44': 'Retail',
	'45': 'Retail',
	'445': 'Grocery stores',
	'4451': 'Grocery stores',
	'452': 'Department and general stores',
	'454': 'Online retail',
	'48': 'Transportation',
	'49': 'Transportation and warehousing',
	'481': 'Airlines',
	'482': 'Railroads',
	'484': 'Trucking',
	'492': 'Couriers and delivery',
	'493': 'Warehousing',
	'51': 'Media and information',
	'511': 'Publishing and software',
	'5112': 'Software',
	'512': 'Film, TV and music',
	'513': 'Publishing and software',
	'5132': 'Software',
	'515': 'Broadcasting',
	'516': 'Broadcasting',
	'517': 'Telecommunications',
	'518': 'Data and web services',
	'519': 'Internet services',
	'52': 'Finance and insurance',
	'522': 'Banking and lending',
	'5221': 'Banking',
	'523': 'Investment and securities',
	'524': 'Insurance',
	'5241': 'Insurance',
	'525': 'Funds and trusts',
	'53': 'Real estate and rental',
	'54': 'Professional services',
	'5415': 'IT services',
	'55': 'Holding company',
	'56': 'Business services',
	'562': 'Waste management',
	'61': 'Education',
	'62': 'Health care',
	'621': 'Outpatient health care',
	'622': 'Hospitals',
	'623': 'Nursing and residential care',
	'71': 'Arts, sports and entertainment',
	'713': 'Amusement, gambling and recreation',
	'72': 'Hotels and restaurants',
	'721': 'Hotels',
	'722': 'Restaurants',
	'81': 'Other services',
	'92': 'Government'
};

export function industryLabel(code: string | null | undefined): string {
	if (!code) return '';
	const digits = code.replace(/\D/g, '');
	for (let n = Math.min(digits.length, 4); n >= 2; n--) {
		const label = NAICS_LABELS[digits.slice(0, n)];
		if (label) return label;
	}
	return '';
}

export function formatMonth(iso: string | null | undefined, withYear = false): string {
	if (!iso) return '';
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return '';
	return d.toLocaleDateString('en-US', {
		month: 'short',
		...(withYear ? { year: 'numeric' } : {}),
		timeZone: 'UTC'
	});
}

/** Money for the company page: "$48K", "$17.7M", "$1.2B", "No fine listed". */
export function formatPenalty(amount: number | null | undefined): string {
	if (!amount || amount <= 0) return 'No fine listed';
	return formatCompactUSD(amount);
}

export function formatCompactUSD(amount: number): string {
	if (amount >= 1e9) return `$${(amount / 1e9).toFixed(1).replace(/\.0$/, '')}B`;
	if (amount >= 1e6) return `$${(amount / 1e6).toFixed(1).replace(/\.0$/, '')}M`;
	if (amount >= 1e3) return `$${Math.round(amount / 1e3)}K`;
	return `$${Math.round(amount).toLocaleString('en-US')}`;
}
