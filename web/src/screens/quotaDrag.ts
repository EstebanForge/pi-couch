export type QuotaSaveStatus = "idle" | "saving" | "saved" | "error";

export function computeDragTargetIndex(params: {
	clientY: number;
	startY: number;
	startIndex: number;
	rowHeight: number;
	slotCenters: readonly number[];
	itemCount: number;
}): number {
	const { clientY, startY, startIndex, rowHeight, slotCenters, itemCount } = params;
	if (itemCount <= 1) return 0;
	if (slotCenters.length === itemCount && slotCenters[itemCount - 1] > slotCenters[0]) {
		let target = 0;
		for (let k = 0; k < itemCount - 1; k++) {
			const midpoint = (slotCenters[k] + slotCenters[k + 1]) / 2;
			if (clientY >= midpoint) {
				target = k + 1;
			} else {
				break;
			}
		}
		return target;
	}
	const h = rowHeight > 0 ? rowHeight : 50;
	return Math.max(0, Math.min(itemCount - 1, startIndex + Math.round((clientY - startY) / h)));
}

export function reorderItem(order: readonly string[], id: string, targetIndex: number): string[] {
	const current = order.indexOf(id);
	if (current < 0 || order.length <= 1) return [...order];
	const clamped = Math.max(0, Math.min(order.length - 1, targetIndex));
	if (clamped === current) return [...order];
	const next = order.filter((x) => x !== id);
	next.splice(clamped, 0, id);
	return next;
}

export function ordersEqual(a: readonly string[], b: readonly string[]): boolean {
	return a.length === b.length && a.every((v, i) => v === b[i]);
}

export type DragPointerEvent = {
	clientY: number;
	pointerId: number;
	button: number;
	pointerType: string;
	preventDefault(): void;
};

// attachDragReorder owns the window-level pointer listeners for one
// drag gesture so rows keep tracking and always clean up even when the
// dragged node moves in the DOM. Returns the cleanup function.
export function attachDragReorder(params: {
	event: DragPointerEvent;
	id: string;
	order: readonly string[];
	list: HTMLElement | null;
	rowSelector: string;
	onReorder: (order: string[]) => void;
	onCommit: (order: string[], baseOrder: string[]) => void;
	onCancel: (baseOrder: string[]) => void;
	onFinish: () => void;
}): () => void {
	const { event, id, order, list, rowSelector, onReorder, onCommit, onCancel, onFinish } = params;
	const startIndex = order.indexOf(id);
	if (startIndex < 0) return () => {};
	event.preventDefault();

	const baseOrder = [...order];
	let currentOrder = [...order];
	const rows = list ? Array.from(list.querySelectorAll<HTMLElement>(rowSelector)) : [];
	const row = rows[startIndex];
	const rowHeight = row?.getBoundingClientRect().height || 50;
	const slotCenters = rows.map((el) => {
		const r = el.getBoundingClientRect();
		return (r.top + r.bottom) / 2;
	});

	let cleaned = false;
	const cleanup = () => {
		if (cleaned) return;
		cleaned = true;
		window.removeEventListener("pointermove", onMove);
		window.removeEventListener("pointerup", onUp);
		window.removeEventListener("pointercancel", onCancelEvent);
		window.removeEventListener("blur", onBlur);
		onFinish();
	};

	const onMove = (ev: PointerEvent) => {
		if (ev.pointerId !== event.pointerId) return;
		const target = computeDragTargetIndex({
			clientY: ev.clientY,
			startY: event.clientY,
			startIndex,
			rowHeight,
			slotCenters,
			itemCount: currentOrder.length,
		});
		if (target === currentOrder.indexOf(id)) return;
		currentOrder = reorderItem(currentOrder, id, target);
		onReorder(currentOrder);
	};

	const onUp = (ev: PointerEvent) => {
		if (ev.pointerId !== event.pointerId) return;
		cleanup();
		if (!ordersEqual(currentOrder, baseOrder)) {
			onCommit(currentOrder, baseOrder);
		}
	};

	const onCancelEvent = (ev: PointerEvent) => {
		if (ev.pointerId !== event.pointerId) return;
		cleanup();
		onCancel(baseOrder);
	};

	const onBlur = () => {
		cleanup();
		onCancel(baseOrder);
	};

	window.addEventListener("pointermove", onMove);
	window.addEventListener("pointerup", onUp);
	window.addEventListener("pointercancel", onCancelEvent);
	window.addEventListener("blur", onBlur);
	return cleanup;
}
