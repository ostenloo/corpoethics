import type { PageServerLoad } from './$types';
import { loadAlignmentMap } from '$lib/server/alignmentMap';

export const load: PageServerLoad = ({ url, fetch, setHeaders }) =>
	loadAlignmentMap(url, fetch, setHeaders);
