import type { Handle, HandleFetch } from '@sveltejs/kit';
import { apiOrigin } from '$lib/server/api';
import { env } from '$env/dynamic/private';

/**
 * Keep the site out of search results until the ownership data earns its place there.
 *
 * Every entity page names a real company and attributes incidents and political
 * donations to it, so a wrong ownership chain is a claim about a real business. At the
 * time of writing `ce eval` puts `exact_chain` at 0.377 against a 0.95 bar, and only
 * about 5 of the 16 brands whose ownership recently changed are flagged as such — so
 * the app will state, for example, that Tylenol belongs to McNeil Consumer Healthcare
 * rather than Kenvue. Search engines cache that long after it is fixed.
 *
 * This does not restrict access: anyone with the link uses the site normally. It only
 * asks crawlers to keep the pages out of their indexes.
 *
 * To allow indexing, set ALLOW_INDEXING=true in the environment - no rebuild needed.
 * The sensible gate is `ce eval` passing.
 *
 * Deliberately NOT paired with a `Disallow` in robots.txt: that would stop crawlers
 * fetching the pages at all, so they would never see this header, and URLs linked from
 * elsewhere could still be indexed without it.
 */
const allowIndexing = env.ALLOW_INDEXING === 'true';

export const handle: Handle = async ({ event, resolve }) => {
	const response = await resolve(event);
	if (!allowIndexing) {
		response.headers.set('X-Robots-Tag', 'noindex');
	}
	return response;
};

/**
 * Forward the visitor's IP to the Go API over the internal Docker network so
 * rate limiting and feedback/edit-token buckets apply per visitor rather than
 * collapsing every SSR request into one container IP.
 */
export const handleFetch: HandleFetch = async ({ event, request, fetch }) => {
	const origin = apiOrigin();
	if (request.url.startsWith(origin + '/') || request.url === origin) {
		const cfIP = event.request.headers.get('cf-connecting-ip');
		const xff = event.request.headers.get('x-forwarded-for');
		if (cfIP) {
			request.headers.set('cf-connecting-ip', cfIP);
		}
		if (xff) {
			request.headers.set('x-forwarded-for', xff);
		} else if (cfIP) {
			request.headers.set('x-forwarded-for', cfIP);
		} else {
			try {
				const addr = event.getClientAddress();
				if (addr) request.headers.set('x-forwarded-for', addr);
			} catch {
				// Unavailable in prerender/test contexts.
			}
		}
	}
	return fetch(request);
};
