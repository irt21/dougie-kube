import { expect, test } from "vitest";
import type { App } from "./api";
import { categories, filterCatalog } from "./filter";

const app = (id: string, category: string, inCatalog = true): App => ({
  id, name: id, description: `${id} description`, category, inCatalog, state: "not-installed", retained: false,
});
const all = [app("jellyfin", "Media"), app("podinfo", "Demo"), app("gone", "Media", false)];

test("matches every search word, ignoring case", () => {
  expect(filterCatalog(all, "JELLY media", "").map((a) => a.id)).toEqual(["jellyfin"]);
  expect(filterCatalog(all, "jelly demo", "")).toEqual([]);
});

test("filters by category and hides apps no longer in the catalog", () => {
  expect(filterCatalog(all, "", "Media").map((a) => a.id)).toEqual(["jellyfin"]);
  expect(categories(all)).toEqual(["Demo", "Media"]);
});
