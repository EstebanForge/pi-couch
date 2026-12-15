import type { Artifact, StreamItem } from "./api";

// seq -> artifact lookup for the transcript chips (D10): the panel list
// derives server-side, the chips need the same records keyed by the
// tool_call seq they came from.
export function artifactsBySeq(arts: Artifact[]): Map<number, Artifact> {
	return new Map(arts.map((a) => [a.seq, a]));
}

// An append carrying an artifact declaration or its tool result makes
// the derived list stale: the call lands first (no refs yet), the
// result follows in its own append and is what completes the record.
export function carriesArtifact(items: StreamItem[]): boolean {
	return items.some(
		(it) => (it.kind === "tool_call" || it.kind === "tool_result") && it.tool_name === "artifact",
	);
}

export type ArtifactFilter = "all" | "markdown" | "html" | "images" | "url" | "file";

// The panel list filter (D8): segmented chips over the kinds.
export function filterByKind(arts: Artifact[], f: ArtifactFilter): Artifact[] {
	return f === "all" ? arts : arts.filter((a) => a.kind === f);
}
