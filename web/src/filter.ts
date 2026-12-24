import type { App } from "./api";

/** True for anything that belongs on the Apps page rather than only in the catalog. */
export const isInstalled = (a: App) => a.state !== "not-installed";

export function filterCatalog(apps: App[], search: string, category: string): App[] {
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  return apps.filter((a) => {
    if (!a.inCatalog || (category && a.category !== category)) return false;
    const text = `${a.name} ${a.id} ${a.description} ${a.category}`.toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

export const categories = (apps: App[]) =>
  [...new Set(apps.filter((a) => a.inCatalog && a.category).map((a) => a.category))].sort();
