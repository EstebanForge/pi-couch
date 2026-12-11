import type { Artifact, StreamItem } from "./api";

// seq -> artifact lookup for the transcript chips (D10): the panel list
// derives server-side, the chips need the same records keyed by the
// tool_call seq they came from.
export function artifactsBySeq(arts: Artifact[]): Map<number, Artifact> {
	return new Map(arts.map((a) => [a.seq, a]));
}

// An append carrying an artifact declaration means the derived list is
// stale; the caller refetches. Result rows never carry artifacts, so
// the check stays cheap on the hot append path.
export function carriesArtifact(items: StreamItem[]): boolean {
	return items.some((it) => it.kind === "tool_call" && it.tool_name === "artifact");
}
