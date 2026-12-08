import { env } from '$env/dynamic/private';
import createClient from 'openapi-fetch';
import type { paths } from '$lib/api/schema';
import type { ApiClient } from '$lib/api/client';

export function apiOrigin(): string {
	return (env.API_ORIGIN || 'http://127.0.0.1:8088').replace(/\/+$/, '');
}

export function adminToken(): string {
	return env.ADMIN_TOKEN || '';
}

/**
 * Server-side typed API client talking directly to the Go API container over the
 * internal Docker network (`API_ORIGIN`).
 */
export function createServerApi(customFetch?: typeof fetch, includeAdmin = false): ApiClient {
	const headers: Record<string, string> = {};
	if (includeAdmin && adminToken()) {
		headers['Authorization'] = `Bearer ${adminToken()}`;
	}
	return createClient<paths>({
		baseUrl: apiOrigin(),
		fetch: customFetch,
		headers
	});
}
