import { createHash, timingSafeEqual } from 'node:crypto';
import { adminToken } from './api';

export const ADMIN_COOKIE = 'ce_admin';

export function expectedCookieValue(): string {
	const token = adminToken();
	if (!token) return '';
	return createHash('sha256').update(`ce-admin-session:${token}`).digest('hex');
}

export function verifyAdminCookie(cookieVal: string | undefined): boolean {
	const expected = expectedCookieValue();
	if (!expected || !cookieVal) return false;
	const a = new TextEncoder().encode(cookieVal);
	const b = new TextEncoder().encode(expected);
	if (a.length !== b.length) return false;
	return timingSafeEqual(a, b);
}

export function verifyRawToken(input: string): boolean {
	const expected = adminToken();
	if (!expected || !input) return false;
	const a = new TextEncoder().encode(input);
	const b = new TextEncoder().encode(expected);
	if (a.length !== b.length) return false;
	return timingSafeEqual(a, b);
}
