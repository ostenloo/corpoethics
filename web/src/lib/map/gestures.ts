/**
 * Pointer, wheel, pinch, touch-tap and keyboard input for the alignment map.
 *
 * Shared by the map renderers so input behaves identically across desktop and
 * touch devices.
 */

export interface GestureTarget {
	canPan(): boolean;
	panBy(dx: number, dy: number): void;
	zoomAt(factor: number, fx: number, fy: number): void;
	/** A step along the zoom ladder: +1 magnifies, −1 widens. Not a factor. */
	zoomStep(dir: 1 | -1): void;
	fit(): void;
	onDragChange?(dragging: boolean): void;
	/** Called while the reader is panning, pinching, wheeling, dragging, zooming or using arrow keys. */
	onInteract?(): void;
	/** Called when a continuous gesture (drag, pan, pinch) finishes. */
	onInteractEnd?(): void;
	/** Called on a valid single-finger touch tap (<300ms, <8px movement). Coordinates are CSS px relative to the plot box. */
	onTouchTap?(x: number, y: number): void;
}

const TAP_MAX_MS = 300;
const TAP_MAX_MOVE_PX = 8;

interface TouchTrack {
	startX: number;
	startY: number;
	lastX: number;
	lastY: number;
	startTime: number;
	moved: boolean;
	interacted: boolean;
	maxTouches: number;
	target: EventTarget | null;
}

export function attachGestures(el: HTMLElement, t: GestureTarget): () => void {
	let dragging = false;
	let from: { x: number; y: number } | null = null;
	let pinchDist = 0;
	let pinchMid: { x: number; y: number } | null = null;
	let touchTrack: TouchTrack | null = null;
	let lastNativeTouchAt = 0;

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

	// ── mouse / synthetic pointer drag ────────────────────────────────────
	function onPointerDown(e: PointerEvent) {
		// When native TouchEvents are active for a touch pointer, let the touch
		// handlers own panning and tap detection so we never double-pan or double-tap.
		if (e.pointerType === 'touch') {
			if (touchTrack || performance.now() - lastNativeTouchAt < 50) return;
		}
		// A lone mouse press at fit does nothing; a lone touch is still tracked,
		// because a second finger may arrive or it may be a tap/pan.
		if (e.pointerType === 'mouse' && (!t.canPan() || e.button !== 0)) return;
		if (e.pointerType === 'mouse') e.preventDefault();

		const startX = e.clientX;
		const startY = e.clientY;
		const startTime = performance.now();
		const isTouchPointer = e.pointerType === 'touch';
		let moved = false;
		let interacted = false;

		from = { x: e.clientX, y: e.clientY };
		if (t.canPan() && !isTouchPointer) setDragging(true);

		// Tracked on window rather than with pointer capture: the pointer routinely
		// leaves the plot mid-drag, and capture on the plot container does not
		// reliably deliver the moves.
		const move = (ev: PointerEvent) => {
			if (!from || pinchDist) return;
			// Native touchstart/touchmove own real touch gestures; skip duplicate pointer moves.
			if (isTouchPointer && (touchTrack || lastNativeTouchAt >= startTime - 10)) return;
			const totalDist = Math.hypot(ev.clientX - startX, ev.clientY - startY);
			if (totalDist >= TAP_MAX_MOVE_PX) moved = true;
			if (totalDist >= 4) {
				interacted = true;
				t.onInteract?.();
			}
			const dx = ev.clientX - from.x;
			const dy = ev.clientY - from.y;
			if (!t.canPan()) return;
			from = { x: ev.clientX, y: ev.clientY };
			setDragging(true);
			t.panBy(dx, dy);
		};
		const up = (ev: PointerEvent) => {
			from = null;
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
			window.removeEventListener('pointercancel', up);

			if (isTouchPointer && (touchTrack || lastNativeTouchAt >= startTime - 10)) {
				return;
			}
			setDragging(false);

			if (interacted) {
				t.onInteractEnd?.();
			}
			if (
				isTouchPointer &&
				ev.type === 'pointerup' &&
				!moved &&
				Math.hypot(ev.clientX - startX, ev.clientY - startY) < TAP_MAX_MOVE_PX &&
				performance.now() - startTime <= TAP_MAX_MS
			) {
				const r = el.getBoundingClientRect();
				t.onTouchTap?.(ev.clientX - r.left, ev.clientY - r.top);
			}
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
			t.onInteract?.();
			t.onInteractEnd?.();
			return;
		}
		// At fit the whole field is already on screen, so swallowing the wheel would
		// trap the page scroll for no benefit.
		if (!t.canPan()) return;
		e.preventDefault();
		const { dx, dy } = normalise(e);
		t.panBy(-dx, -dy);
		t.onInteract?.();
		t.onInteractEnd?.();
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

	// ── touch: single-finger pan / tap + two-finger pinch ─────────────────
	function touchInfo(e: TouchEvent) {
		const [a, b] = [e.touches[0], e.touches[1]];
		return {
			dist: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY),
			mid: { x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2 }
		};
	}

	function onTouchStart(e: TouchEvent) {
		lastNativeTouchAt = performance.now();
		if (e.touches.length === 1) {
			const p = e.touches[0];
			touchTrack = {
				startX: p.clientX,
				startY: p.clientY,
				lastX: p.clientX,
				lastY: p.clientY,
				startTime: performance.now(),
				moved: false,
				interacted: false,
				maxTouches: 1,
				target: e.target
			};
			return;
		}
		if (e.touches.length >= 2) {
			if (touchTrack) {
				touchTrack.maxTouches = Math.max(touchTrack.maxTouches, e.touches.length);
				touchTrack.moved = true;
			}
			const { dist, mid } = touchInfo(e);
			pinchDist = dist;
			pinchMid = mid;
			setDragging(false);
			t.onInteract?.();
		}
	}

	function onTouchMove(e: TouchEvent) {
		lastNativeTouchAt = performance.now();
		if (e.touches.length >= 2 && pinchDist && pinchMid) {
			e.preventDefault();
			const { dist, mid } = touchInfo(e);
			const { fx, fy } = frac(mid.x, mid.y);
			if (dist > 0) t.zoomAt(pinchDist / dist, fx, fy);
			if (t.canPan()) t.panBy(mid.x - pinchMid.x, mid.y - pinchMid.y);
			pinchDist = dist;
			pinchMid = mid;
			t.onInteract?.();
			return;
		}
		if (e.touches.length === 1 && touchTrack && !pinchDist) {
			const p = e.touches[0];
			const totalDist = Math.hypot(p.clientX - touchTrack.startX, p.clientY - touchTrack.startY);
			if (totalDist >= TAP_MAX_MOVE_PX) touchTrack.moved = true;
			if (totalDist >= 4) {
				touchTrack.interacted = true;
				t.onInteract?.();
			}
			const dx = p.clientX - touchTrack.lastX;
			const dy = p.clientY - touchTrack.lastY;
			touchTrack.lastX = p.clientX;
			touchTrack.lastY = p.clientY;
			if (t.canPan()) {
				e.preventDefault();
				setDragging(true);
				t.panBy(dx, dy);
			}
		}
	}

	function onTouchEnd(e: TouchEvent) {
		lastNativeTouchAt = performance.now();
		if (e.touches.length < 2 && pinchDist) {
			pinchDist = 0;
			pinchMid = null;
			t.onInteractEnd?.();
		}
		if (e.touches.length === 0 && touchTrack) {
			const st = touchTrack;
			touchTrack = null;
			setDragging(false);
			if (st.interacted) {
				t.onInteractEnd?.();
			}
			if (e.type === 'touchend' && st.maxTouches === 1 && !st.moved) {
				const ct = e.changedTouches[0];
				const endX = ct ? ct.clientX : st.lastX;
				const endY = ct ? ct.clientY : st.lastY;
				const totalDist = Math.hypot(endX - st.startX, endY - st.startY);
				const elapsed = performance.now() - st.startTime;
				if (totalDist < TAP_MAX_MOVE_PX && elapsed <= TAP_MAX_MS) {
					// Ignore taps on interactive UI overlays inside the plot box (e.g. tap picker).
					const targetEl = st.target as Element | null;
					if (!targetEl?.closest('[data-testid="map-tap-picker"], .tip-go')) {
						const r = el.getBoundingClientRect();
						t.onTouchTap?.(endX - r.left, endY - r.top);
					}
				}
			}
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
				t.onInteract?.();
				t.onInteractEnd?.();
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
				t.onInteract?.();
				t.onInteractEnd?.();
				return;
			case '-':
			case '_':
				e.preventDefault();
				t.zoomStep(-1);
				t.onInteract?.();
				t.onInteractEnd?.();
				return;
			case '0':
				e.preventDefault();
				t.fit();
				t.onInteract?.();
				t.onInteractEnd?.();
		}
	}

	el.addEventListener('pointerdown', onPointerDown);
	// Registered explicitly as non-passive: if the framework registers it as passive,
	// preventDefault() is silently ignored and the page scrolls under the map.
	el.addEventListener('wheel', onWheel, { passive: false });
	el.addEventListener('touchstart', onTouchStart, { passive: true });
	el.addEventListener('touchmove', onTouchMove, { passive: false });
	el.addEventListener('touchend', onTouchEnd, { passive: true });
	el.addEventListener('touchcancel', onTouchEnd, { passive: true });
	el.addEventListener('keydown', onKeyDown);

	return () => {
		el.removeEventListener('pointerdown', onPointerDown);
		el.removeEventListener('wheel', onWheel);
		el.removeEventListener('touchstart', onTouchStart);
		el.removeEventListener('touchmove', onTouchMove);
		el.removeEventListener('touchend', onTouchEnd);
		el.removeEventListener('touchcancel', onTouchEnd);
		el.removeEventListener('keydown', onKeyDown);
	};
}
