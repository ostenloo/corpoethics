/**
 * Pointer, wheel, pinch and keyboard input for the alignment map.
 *
 * Shared by all three renderers so input behaves identically whichever one is being
 * compared; only the drawing differs.
 */

export interface GestureTarget {
	canPan(): boolean;
	panBy(dx: number, dy: number): void;
	zoomAt(factor: number, fx: number, fy: number): void;
	/** A step along the zoom ladder: +1 magnifies, −1 widens. Not a factor. */
	zoomStep(dir: 1 | -1): void;
	fit(): void;
	onDragChange?(dragging: boolean): void;
}

export function attachGestures(el: HTMLElement, t: GestureTarget): () => void {
	let dragging = false;
	let from: { x: number; y: number } | null = null;
	let pinchDist = 0;
	let pinchMid: { x: number; y: number } | null = null;

	const setDragging = (v: boolean) => {
		if (dragging === v) return;
		dragging = v;
		t.onDragChange?.(v);
	};

	const frac = (clientX: number, clientY: number) => {
		const r = el.getBoundingClientRect();
		return {
			fx: r.width ? (clientX - r.left) / r.width : 0.5,
			fy: r.height ? (clientY - r.top) / r.height : 0.5
		};
	};

	// ── mouse / single-pointer drag ───────────────────────────────────────
	function onPointerDown(e: PointerEvent) {
		// A lone mouse press at fit does nothing; a lone touch is still tracked,
		// because a second finger may arrive and turn it into a pinch.
		if (e.pointerType === 'mouse' && (!t.canPan() || e.button !== 0)) return;
		if (e.pointerType === 'mouse') e.preventDefault();
		from = { x: e.clientX, y: e.clientY };
		if (t.canPan()) setDragging(true);

		// Tracked on window rather than with pointer capture: the pointer routinely
		// leaves the plot mid-drag, and capture on the plot container does not
		// reliably deliver the moves.
		const move = (ev: PointerEvent) => {
			if (!from || pinchDist) return;
			const dx = ev.clientX - from.x;
			const dy = ev.clientY - from.y;
			if (!t.canPan()) return;
			from = { x: ev.clientX, y: ev.clientY };
			t.panBy(dx, dy);
		};
		const up = () => {
			from = null;
			setDragging(false);
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		window.addEventListener('pointercancel', up);
	}

	// ── wheel: pan when zoomed in, zoom with ctrl/⌘ (and trackpad pinch) ──
	function onWheel(e: WheelEvent) {
		// Browsers report a trackpad pinch as ctrl+wheel.
		if (e.ctrlKey || e.metaKey) {
			e.preventDefault();
			const { fx, fy } = frac(e.clientX, e.clientY);
			t.zoomAt(Math.exp(normalise(e).dy * 0.0025), fx, fy);
			return;
		}
		// At fit the whole field is already on screen, so swallowing the wheel would
		// trap the page scroll for no benefit.
		if (!t.canPan()) return;
		e.preventDefault();
		const { dx, dy } = normalise(e);
		t.panBy(-dx, -dy);
	}

	function normalise(e: WheelEvent): { dx: number; dy: number } {
		let { deltaX: dx, deltaY: dy } = e;
		if (e.deltaMode === 1) {
			dx *= 16;
			dy *= 16;
		} else if (e.deltaMode === 2) {
			const r = el.getBoundingClientRect();
			dx *= r.width;
			dy *= r.height;
		}
		return { dx, dy };
	}

	// ── two-finger touch pinch ────────────────────────────────────────────
	function touchInfo(e: TouchEvent) {
		const [a, b] = [e.touches[0], e.touches[1]];
		return {
			dist: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY),
			mid: { x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2 }
		};
	}

	function onTouchStart(e: TouchEvent) {
		if (e.touches.length !== 2) return;
		const { dist, mid } = touchInfo(e);
		pinchDist = dist;
		pinchMid = mid;
		setDragging(false);
	}

	function onTouchMove(e: TouchEvent) {
		if (e.touches.length !== 2 || !pinchDist || !pinchMid) return;
		e.preventDefault();
		const { dist, mid } = touchInfo(e);
		const { fx, fy } = frac(mid.x, mid.y);
		if (dist > 0) t.zoomAt(pinchDist / dist, fx, fy);
		if (t.canPan()) t.panBy(mid.x - pinchMid.x, mid.y - pinchMid.y);
		pinchDist = dist;
		pinchMid = mid;
	}

	function onTouchEnd(e: TouchEvent) {
		if (e.touches.length < 2) {
			pinchDist = 0;
			pinchMid = null;
		}
	}

	// ── keyboard ──────────────────────────────────────────────────────────
	function onKeyDown(e: KeyboardEvent) {
		const step = e.shiftKey ? 120 : 40;
		switch (e.key) {
			case 'ArrowLeft':
			case 'ArrowRight':
			case 'ArrowUp':
			case 'ArrowDown': {
				if (!t.canPan()) return;
				e.preventDefault();
				const dx = e.key === 'ArrowLeft' ? step : e.key === 'ArrowRight' ? -step : 0;
				const dy = e.key === 'ArrowUp' ? step : e.key === 'ArrowDown' ? -step : 0;
				t.panBy(dx, dy);
				return;
			}
			case '+':
			case '=':
				e.preventDefault();
				t.zoomStep(1);
				return;
			case '-':
			case '_':
				e.preventDefault();
				t.zoomStep(-1);
				return;
			case '0':
				e.preventDefault();
				t.fit();
		}
	}

	el.addEventListener('pointerdown', onPointerDown);
	// Registered explicitly as non-passive: if the framework registers it as passive,
	// preventDefault() is silently ignored and the page scrolls under the map.
	el.addEventListener('wheel', onWheel, { passive: false });
	el.addEventListener('touchstart', onTouchStart, { passive: true });
	el.addEventListener('touchmove', onTouchMove, { passive: false });
	el.addEventListener('touchend', onTouchEnd, { passive: true });
	el.addEventListener('keydown', onKeyDown);

	return () => {
		el.removeEventListener('pointerdown', onPointerDown);
		el.removeEventListener('wheel', onWheel);
		el.removeEventListener('touchstart', onTouchStart);
		el.removeEventListener('touchmove', onTouchMove);
		el.removeEventListener('touchend', onTouchEnd);
		el.removeEventListener('keydown', onKeyDown);
	};
}
