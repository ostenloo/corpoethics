import createClient from 'openapi-fetch';
import type { paths } from './schema';

export type ApiClient = ReturnType<typeof createClient<paths>>;

/**
 * Browser-safe API client. Uses same-origin relative URLs (`/v1/...`) so there
 * is no CORS (spec v2 §C.1).
 */
export function createBrowserApi(customFetch?: typeof fetch): ApiClient {
	return createClient<paths>({
		baseUrl: '',
		fetch: customFetch
	});
}

export type { paths, components } from './schema';
