export function relTime(iso: string): string {
	const t = Date.parse(iso);
	if (Number.isNaN(t)) return "";
	const s = Math.max(0, (Date.now() - t) / 1000);
	if (s < 60) return "now";
	if (s < 3600) return `${Math.floor(s / 60)}m`;
	if (s < 86400) return `${Math.floor(s / 3600)}h`;
	return `${Math.floor(s / 86400)}d`;
}

// Countdown to a future deadline (quota resets), unlike relTime which
// speaks elapsed-past time. Returns "in 45m" style fragments so the
// caller renders "Resets in 45m"; "now" once the moment has arrived.
export function untilTime(iso: string): string {
	const t = Date.parse(iso);
	if (Number.isNaN(t)) return "";
	const remaining = t - Date.now();
	if (remaining <= 0) return "now";
	const minutes = Math.max(1, Math.ceil(remaining / 60_000));
	const days = Math.floor(minutes / 1_440);
	const hours = Math.floor((minutes % 1_440) / 60);
	const rest = minutes % 60;
	if (days > 0) return hours > 0 ? `in ${days}d ${hours}h` : `in ${days}d`;
	if (hours > 0) return rest > 0 ? `in ${hours}h ${rest}m` : `in ${hours}h`;
	return `in ${rest}m`;
}

export function short(text: string, max: number): string {
	const line = text.split("\n", 1)[0].trim();
	return line.length > max ? `${line.slice(0, max - 1)}…` : line;
}

// tildify shortens the server's home prefix to ~. The server's home
// rides /api/version; without it a generic single-user /home/<user>
// match still applies.
export function tildify(path: string, home = ""): string {
	if (home) {
		const esc = home.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
		const re = new RegExp(`^${esc}(?=/|$)`);
		return path.replace(re, "~");
	}
	return path.replace(/^\/home\/[^/]+(?=\/|$)/, "~");
}

// Chilean number format: dot as the thousand separator, comma decimals.
const clInt = new Intl.NumberFormat("es-CL");
export function thousand(n: number): string {
	return clInt.format(n);
}
