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
