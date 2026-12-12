import { type RefObject, useEffect, useRef } from "react";

// Live mic level strip shown while the server dictation engine records.
// Bars mirror around the vertical center, drawn from RMS levels the
// engine pushes into a shared ref about 20 times per second. Canvas
// rather than DOM bars: one element, one rAF, no per-frame React work.
// Sits absolutely over the textarea so the composer keeps its height;
// bar height caps so a grown (long-draft) textarea still reads as a strip.
export function MicWave({ levels }: { levels: RefObject<number[]> }) {
	const canvas = useRef<HTMLCanvasElement>(null);
	useEffect(() => {
		let raf = 0;
		const draw = () => {
			const el = canvas.current;
			const ctx = el?.getContext("2d");
			if (el && ctx) {
				const dpr = window.devicePixelRatio || 1;
				const w = el.clientWidth * dpr;
				const h = el.clientHeight * dpr;
				if (el.width !== w || el.height !== h) {
					el.width = w;
					el.height = h;
				}
				ctx.clearRect(0, 0, w, h);
				const data = levels.current ?? [];
				const barW = 2 * dpr;
				const step = 4 * dpr;
				const count = Math.max(1, Math.floor(w / step));
				const mid = h / 2;
				const maxBar = Math.min(h - 4 * dpr, 40 * dpr);
				ctx.fillStyle = "rgb(239 68 68)";
				for (let i = 0; i < count; i++) {
					// While history is thinner than the grid it stretches across
					// the full strip; at n == count both mappings coincide, and
					// past that bars slide left uniformly per new sample.
					const n = data.length;
					const idx = n < count ? Math.floor(((count - 1 - i) * n) / count) : n - count + i;
					const v = n === 0 ? 0.02 : Math.min(1, Math.sqrt(data[idx] * 8));
					const bh = Math.max(2 * dpr, v * maxBar);
					ctx.fillRect(i * step, mid - bh / 2, barW, bh);
				}
			}
			raf = requestAnimationFrame(draw);
		};
		raf = requestAnimationFrame(draw);
		return () => cancelAnimationFrame(raf);
	}, [levels]);
	return (
		<canvas
			ref={canvas}
			className="pointer-events-none absolute inset-0 h-full w-full"
			aria-hidden="true"
		/>
	);
}
