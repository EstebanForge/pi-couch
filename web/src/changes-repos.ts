// changes-repos.ts — the repo picker state for non-repo session cwds
// (plan R1-R3): pin the chosen repository per session, and decide what
// the screen shows from a scan's hits.

import type { RepoHit } from "./api";

// Per-session pin, same localStorage discipline as the comment tray.
const pickKey = (sessionKey: string): string => `pi-couch-repo:${sessionKey}`;

export function loadPick(sessionKey: string): string | null {
	try {
		return localStorage.getItem(pickKey(sessionKey));
	} catch {
		return null;
	}
}

export function savePick(sessionKey: string, repoPath: string): void {
	try {
		localStorage.setItem(pickKey(sessionKey), repoPath);
	} catch {
		// storage blocked: the pin lives in memory for this view
	}
}

export function dropPick(sessionKey: string): void {
	try {
		localStorage.removeItem(pickKey(sessionKey));
	} catch {
		// storage blocked: nothing persisted to clean up
	}
}

// What the screen shows once the cwd is not a repo: one found repo
// needs no choice, several list the picker, none is the plain empty
// state.
export type PickerMode = "autopick" | "picker" | "none";

export function pickerMode(repos: RepoHit[]): PickerMode {
	if (repos.length === 1) return "autopick";
	if (repos.length > 1) return "picker";
	return "none";
}
