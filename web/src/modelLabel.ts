// Fireworks-style ids carry the account path inline
// (fireworks/accounts/fireworks/models/x); the account segment repeats
// the provider and only eats the phone's width. Drop it for display;
// the wire id stays untouched.
export const modelLabel = (id: string): string =>
	id.replace(/^([^/]+)\/accounts\/[^/]+\/(.+)$/, "$1/$2");

// Split the shortened label so pickers can show the model name on its
// own line and keep the provider/path as a small subtitle.
export const modelParts = (id: string): { name: string; subtitle: string } => {
	const parts = modelLabel(id).split("/");
	const name = parts.pop() ?? id;
	return { name, subtitle: parts.join("/") };
};
