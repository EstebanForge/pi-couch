import { FaCheck, FaXmark } from "../components/fa";
import { Spinner } from "../components/Spinner";
import type { QuotaSaveStatus } from "./quotaDrag";

export function SaveBadge({ status, error }: { status: QuotaSaveStatus; error: string | null }) {
	if (status === "saving") {
		return (
			<span
				className="flex items-center gap-1.5 text-[11px] font-medium text-muted"
				aria-live="polite"
			>
				<Spinner size={11} />
				Saving…
			</span>
		);
	}
	if (status === "saved") {
		return (
			<span
				className="flex items-center gap-1 text-[11px] font-medium text-success"
				aria-live="polite"
			>
				<FaCheck size={10} />
				Saved
			</span>
		);
	}
	if (status === "error") {
		return (
			<span className="flex items-center gap-1 text-[11px] font-medium text-error" role="alert">
				<FaXmark size={11} />
				{error ?? "Save failed"}
			</span>
		);
	}
	return null;
}
