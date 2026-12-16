// changes-diff.ts — one file's unified diff parsed into rows with both
// side line numbers: `line` is the row's place on the + side, `oldLine`
// its place on the - side. Del rows (and only those) anchor comments to
// the file as it was before the change.
export type DiffRow = {
	kind: "meta" | "hunk" | "add" | "del" | "ctx";
	text: string;
	line?: number;
	oldLine?: number;
};

export function parseDiff(diff: string): DiffRow[] {
	const rows: DiffRow[] = [];
	let a = 0; // line number on the - side
	let b = 0; // line number on the + side
	// File headers sit between the "diff" line and the first hunk; a
	// deleted line's content can itself start with "---", so headers
	// are only recognized inside that span.
	let inHeader = false;
	const split = diff.split("\n");
	// A trailing newline yields a phantom last row at N+1.
	if (split.length > 1 && split[split.length - 1] === "") split.pop();
	for (const raw of split) {
		if (raw.startsWith("@@")) {
			inHeader = false;
			const m = raw.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)/);
			a = m ? Number.parseInt(m[1], 10) : 0;
			b = m ? Number.parseInt(m[2], 10) : 0;
			rows.push({ kind: "hunk", text: raw });
		} else if (inHeader || raw.startsWith("diff ")) {
			inHeader = true;
			rows.push({ kind: "meta", text: raw });
		} else if (raw.startsWith("+")) {
			rows.push({ kind: "add", text: raw.slice(1), line: b });
			b++;
		} else if (raw.startsWith("-")) {
			rows.push({ kind: "del", text: raw.slice(1), oldLine: a });
			a++;
		} else if (raw.startsWith("\\")) {
			rows.push({ kind: "meta", text: raw }); // no newline marker consumes nothing
		} else {
			rows.push({ kind: "ctx", text: raw.replace(/^ /, ""), line: b, oldLine: a });
			b++;
			a++;
		}
	}
	return rows;
}
