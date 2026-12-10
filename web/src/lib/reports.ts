import { browser } from '$app/environment';

export const STORAGE_KEY = 'corpoethics.reports';
const MAX_REPORTS = 20;

export interface SavedReport {
	id: string;
	edit_token: string;
	created_at: string;
	updated_at: string;
	mode: string;
	length: string;
	label: string;
}

type Listener = (reports: SavedReport[]) => void;
const listeners = new Set<Listener>();

function notify() {
	const list = listSavedReports();
	for (const fn of listeners) {
		fn(list);
	}
}

export function subscribeSavedReports(fn: Listener): () => void {
	listeners.add(fn);
	if (browser) {
		fn(listSavedReports());
	}
	return () => listeners.delete(fn);
}

export function isStorageAvailable(): boolean {
	if (!browser) return false;
	try {
		const testKey = '__ce_storage_test__';
		window.localStorage.setItem(testKey, '1');
		window.localStorage.removeItem(testKey);
		return true;
	} catch {
		return false;
	}
}

export function listSavedReports(): SavedReport[] {
	if (!browser) return [];
	try {
		const raw = window.localStorage.getItem(STORAGE_KEY);
		if (!raw) return [];
		const parsed = JSON.parse(raw);
		if (!Array.isArray(parsed)) return [];
		return parsed.filter(
			(item): item is SavedReport =>
				item && typeof item.id === 'string' && typeof item.edit_token === 'string'
		);
	} catch {
		return [];
	}
}

function writeList(items: SavedReport[]): boolean {
	if (!browser) return false;
	try {
		window.localStorage.setItem(STORAGE_KEY, JSON.stringify(items.slice(0, MAX_REPORTS)));
		notify();
		return true;
	} catch {
		return false;
	}
}

export function formatDefaultLabel(products: string[], date = new Date()): string {
	const monthDay = date.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
	const clean = products.map((p) => p.trim()).filter(Boolean);
	if (clean.length === 0) return monthDay;
	const preview = clean.slice(0, 2).join(', ');
	return `${monthDay} · ${preview}`;
}

export function saveReport(entry: SavedReport): boolean {
	const existing = listSavedReports();
	const prev = existing.find((r) => r.id === entry.id);
	const merged: SavedReport = {
		...entry,
		created_at: prev?.created_at || entry.created_at || new Date().toISOString(),
		updated_at: entry.updated_at || new Date().toISOString(),
		label: entry.label || prev?.label || formatDefaultLabel([])
	};
	const rest = existing.filter((r) => r.id !== entry.id);
	return writeList([merged, ...rest]);
}

export function getSavedReport(id: string): SavedReport | null {
	return listSavedReports().find((r) => r.id === id) ?? null;
}

export function getEditToken(id: string): string | null {
	return getSavedReport(id)?.edit_token ?? null;
}

export function renameSavedReport(id: string, label: string): boolean {
	const trimmed = label.trim();
	if (!trimmed) return false;
	const list = listSavedReports().map((r) =>
		r.id === id ? { ...r, label: trimmed, updated_at: new Date().toISOString() } : r
	);
	return writeList(list);
}

export function forgetSavedReport(id: string): boolean {
	const list = listSavedReports().filter((r) => r.id !== id);
	return writeList(list);
}

/**
 * Captures `#edit=<token>` from the current URL fragment on `/r/{id}`, saves it to
 * localStorage, and immediately strips the fragment via history.replaceState so
 * browser history and screenshots don't retain the secret (spec v3).
 */
export function captureEditFragment(
	profileId: string,
	meta?: { mode?: string; length?: string; products?: string[] }
): string | null {
	if (!browser) return null;
	const hash = window.location.hash;
	if (!hash || !hash.startsWith('#edit=')) {
		return getEditToken(profileId);
	}
	const token = decodeURIComponent(hash.slice('#edit='.length)).trim();
	if (token) {
		const prev = getSavedReport(profileId);
		const now = new Date().toISOString();
		saveReport({
			id: profileId,
			edit_token: token,
			created_at: prev?.created_at || now,
			updated_at: now,
			mode: meta?.mode || prev?.mode || 'values',
			length: meta?.length || prev?.length || 'short',
			label: prev?.label || formatDefaultLabel(meta?.products || [])
		});
	}
	try {
		window.history.replaceState(null, '', window.location.pathname + window.location.search);
	} catch {
		// ignore history errors in restricted frames
	}
	return token || getEditToken(profileId);
}
