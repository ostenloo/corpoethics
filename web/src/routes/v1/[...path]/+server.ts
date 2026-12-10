import type { RequestHandler } from '@sveltejs/kit';
import { apiOrigin } from '$lib/server/api';

/**
 * Fallback same-origin proxy for public `/v1/*` requests when running `node build`
 * without a reverse proxy in front (e.g. local preview or Playwright tests).
 * In production, Cloudflare Tunnel routes `/v1/*` directly to `api:8088` and
 * blocks `/v1/admin/*`. We also refuse `/v1/admin/*` here as defense in depth.
 */
const proxy: RequestHandler = async ({ params, request, url, fetch }) => {
	const subpath = params.path || '';
	if (subpath === 'admin' || subpath.startsWith('admin/')) {
		return new Response(
			JSON.stringify({
				type: 'about:blank',
				title: 'Forbidden',
				status: 403,
				detail: 'admin API is not exposed through the public web proxy'
			}),
			{ status: 403, headers: { 'Content-Type': 'application/problem+json' } }
		);
	}

	const target = `${apiOrigin()}/v1/${subpath}${url.search}`;
	const headers = new Headers();
	const ct = request.headers.get('content-type');
	if (ct) headers.set('content-type', ct);
	const inm = request.headers.get('if-none-match');
	if (inm) headers.set('if-none-match', inm);
	const editToken = request.headers.get('x-edit-token');
	if (editToken) headers.set('x-edit-token', editToken);

	const init: RequestInit = {
		method: request.method,
		headers
	};
	if (request.method !== 'GET' && request.method !== 'HEAD') {
		init.body = await request.arrayBuffer();
	}

	const upstream = await fetch(target, init);
	const outHeaders = new Headers();
	const upCT = upstream.headers.get('content-type');
	if (upCT) outHeaders.set('content-type', upCT);
	const etag = upstream.headers.get('etag');
	if (etag) outHeaders.set('etag', etag);
	const retry = upstream.headers.get('retry-after');
	if (retry) outHeaders.set('retry-after', retry);

	return new Response(upstream.body, {
		status: upstream.status,
		headers: outHeaders
	});
};

export const GET = proxy;
export const POST = proxy;
export const PATCH = proxy;
export const DELETE = proxy;
