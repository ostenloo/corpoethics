import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';

// One map now (spec-v4 D1). A report is a layer on the public map rather than a
// separate page, so this permanently redirects and the old page is gone.
export const load: PageServerLoad = ({ params, url }) => {
	const q = new URLSearchParams(url.searchParams);
	q.set('report', params.id);
	redirect(301, `/map?${q.toString()}`);
};
