// Lightbox.tsx — fullscreen image viewer shared by chat images and the
// artifact slideshow. Pinch or wheel to zoom, double-tap toggles 2.5x
// at the tapped point, +/− step the zoom, drag pans, tap the dark area
// or X closes.
import { useRef, useState } from "react";
import { FaMinus, FaPlus, FaXmark } from "./fa";

const ZOOM_MAX = 8;

export function Lightbox({ src, onClose }: { src: string; onClose: () => void }) {
	const [t, setT] = useState({ s: 1, x: 0, y: 0 });
	const ptrs = useRef(new Map<number, { x: number; y: number }>());
	const pinch = useRef<{
		d0: number;
		s0: number;
		m0x: number;
		m0y: number;
		x: number;
		y: number;
	} | null>(null);
	const drag = useRef<{ px: number; py: number; x: number; y: number } | null>(null);
	const moved = useRef(false);
	const box = useRef<HTMLDivElement | null>(null);

	const clamp = (v: number) => Math.min(ZOOM_MAX, Math.max(1, v));
	const apply = (s: number, x: number, y: number) =>
		setT(s <= 1 ? { s: 1, x: 0, y: 0 } : { s, x, y });
	const step = (f: number) => apply(clamp(t.s * f), t.x, t.y);

	const onDown = (e: React.PointerEvent) => {
		(e.target as Element).setPointerCapture?.(e.pointerId);
		ptrs.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
		moved.current = false;
		if (ptrs.current.size === 2) {
			const [a, b] = [...ptrs.current.values()];
			pinch.current = {
				d0: Math.hypot(a.x - b.x, a.y - b.y),
				s0: t.s,
				m0x: (a.x + b.x) / 2,
				m0y: (a.y + b.y) / 2,
				x: t.x,
				y: t.y,
			};
			drag.current = null;
		} else {
			drag.current = { px: e.clientX, py: e.clientY, x: t.x, y: t.y };
		}
	};
	const onMove = (e: React.PointerEvent) => {
		if (!ptrs.current.has(e.pointerId)) return;
		ptrs.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
		moved.current = true;
		if (pinch.current && ptrs.current.size >= 2) {
			const [a, b] = [...ptrs.current.values()];
			const d = Math.hypot(a.x - b.x, a.y - b.y);
			const mx = (a.x + b.x) / 2;
			const my = (a.y + b.y) / 2;
			const p = pinch.current;
			apply(clamp(p.s0 * (d / p.d0)), p.x + (mx - p.m0x), p.y + (my - p.m0y));
		} else if (drag.current && t.s > 1) {
			const dg = drag.current;
			apply(t.s, dg.x + (e.clientX - dg.px), dg.y + (e.clientY - dg.py));
		}
	};
	const onUp = (e: React.PointerEvent) => {
		ptrs.current.delete(e.pointerId);
		if (ptrs.current.size < 2) pinch.current = null;
		if (ptrs.current.size === 0) drag.current = null;
		if (t.s <= 1) apply(1, 0, 0);
	};
	const onDouble = (e: React.MouseEvent) => {
		const r = box.current?.getBoundingClientRect();
		if (!r) return;
		if (t.s > 1) {
			apply(1, 0, 0);
			return;
		}
		// Keep the tapped point fixed under the new scale.
		const S = 2.5;
		const cx = e.clientX - r.left - r.width / 2;
		const cy = e.clientY - r.top - r.height / 2;
		apply(S, cx * (t.s - S), cy * (t.s - S));
	};

	return (
		// biome-ignore lint/a11y/useKeyWithClickEvents: backdrop tap-close is a pointer affordance; keyboard users close via the labeled Close button
		<div
			ref={box}
			className="fixed inset-0 z-[60] flex touch-none items-center justify-center bg-black/95"
			role="dialog"
			aria-label="Image viewer"
			onPointerDown={onDown}
			onPointerMove={onMove}
			onPointerUp={onUp}
			onPointerCancel={onUp}
			onDoubleClick={onDouble}
			onWheel={(e) => apply(clamp(t.s * (e.deltaY < 0 ? 1.15 : 0.87)), t.x, t.y)}
			onClick={() => {
				if (t.s <= 1 && !moved.current) onClose();
			}}
		>
			<img
				src={src}
				alt="image enlarged"
				draggable={false}
				className="max-h-full max-w-full select-none object-contain"
				style={{ transform: `translate(${t.x}px, ${t.y}px) scale(${t.s})` }}
			/>
			<div className="absolute bottom-5 left-1/2 flex -translate-x-1/2 gap-2">
				<button
					type="button"
					aria-label="Zoom out"
					disabled={t.s <= 1}
					className="press-scale grid size-11 place-items-center rounded-full bg-white/10 text-base-content disabled:opacity-40"
					onPointerDown={(e) => e.stopPropagation()}
					onClick={(e) => {
						e.stopPropagation();
						step(1 / 1.25);
					}}
				>
					<FaMinus size={16} />
				</button>
				<button
					type="button"
					aria-label="Zoom in"
					disabled={t.s >= ZOOM_MAX}
					className="press-scale grid size-11 place-items-center rounded-full bg-white/10 text-base-content disabled:opacity-40"
					onPointerDown={(e) => e.stopPropagation()}
					onClick={(e) => {
						e.stopPropagation();
						step(1.25);
					}}
				>
					<FaPlus size={16} />
				</button>
			</div>
			<button
				type="button"
				aria-label="Close image"
				className="absolute right-3 top-3 grid h-11 w-11 place-items-center rounded-full bg-white/10 text-base-content"
				onPointerDown={(e) => e.stopPropagation()}
				onClick={(e) => {
					e.stopPropagation();
					onClose();
				}}
			>
				<FaXmark size={18} />
			</button>
		</div>
	);
}
