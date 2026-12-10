import type { Handle } from '@sveltejs/kit';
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
