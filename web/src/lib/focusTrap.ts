/**
 * Shared focus-trap and body scroll-lock helpers for mobile dialogs and sheets.
 */

const FOCUSABLE_SELECTOR = [
	'a[href]',
	'button:not([disabled])',
	'input:not([disabled]):not([type="hidden"])',
	'select:not([disabled])',
	'textarea:not([disabled])',
	'[tabindex]:not([tabindex="-1"])'
].join(', ');

export function getFocusable(container: HTMLElement): HTMLElement[] {
	return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter((el) => {
		if (el.hasAttribute('disabled') || el.getAttribute('aria-hidden') === 'true') return false;
		const style = window.getComputedStyle(el);
		if (style.display === 'none' || style.visibility === 'hidden') return false;
		return el.getClientRects().length > 0;
	});
}

export function trapFocus(container: HTMLElement): () => void {
	const onKeyDown = (e: KeyboardEvent) => {
		if (e.key !== 'Tab') return;
		const list = getFocusable(container);
		if (list.length === 0) {
			e.preventDefault();
			return;
		}
		const first = list[0];
		const last = list[list.length - 1];
		const active = document.activeElement as HTMLElement | null;

		if (e.shiftKey) {
			if (!active || !container.contains(active) || active === first) {
				e.preventDefault();
				last.focus();
			}
		} else {
			if (!active || !container.contains(active) || active === last) {
				e.preventDefault();
				first.focus();
			}
		}
	};

	document.addEventListener('keydown', onKeyDown, true);
	return () => document.removeEventListener('keydown', onKeyDown, true);
}

let scrollLockCount = 0;
let prevBodyOverflow = '';
let prevHtmlOverflow = '';

export function lockBodyScroll(): () => void {
	if (typeof document === 'undefined') return () => {};
	if (scrollLockCount === 0) {
		prevBodyOverflow = document.body.style.overflow;
		prevHtmlOverflow = document.documentElement.style.overflow;
		document.body.style.overflow = 'hidden';
		document.documentElement.style.overflow = 'hidden';
	}
	scrollLockCount += 1;
	let released = false;
	return () => {
		if (released) return;
		released = true;
		scrollLockCount = Math.max(0, scrollLockCount - 1);
		if (scrollLockCount === 0) {
			document.body.style.overflow = prevBodyOverflow;
			document.documentElement.style.overflow = prevHtmlOverflow;
		}
	};
}
