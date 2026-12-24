import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { type App, api } from "../api";
import { Alert, Button, Icon, Status } from "../components/ui";
import { categories, filterCatalog, isInstalled } from "../filter";
import { useAction, useApps } from "../queries";
import { Grid } from "./Apps";

export function CatalogPage() {
  const apps = useApps();
  const source = useQuery({ queryKey: ["apps", "catalog"], queryFn: api.catalog });
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("");
  const shown = filterCatalog(apps, search, category);
  return (
    <>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h1 className="text-2xl font-semibold">Catalog</h1>
        {source.data?.revision && <span className="text-sm text-muted">{shortRevision(source.data.revision)}</span>}
      </div>
      <div className="mt-5 flex flex-wrap gap-3">
        <input
          type="search"
          aria-label="Search apps"
          placeholder="Search apps"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          className="w-full max-w-sm rounded-md border border-line bg-panel px-3 py-2 text-sm"
        />
        <select
          aria-label="Category"
          value={category}
          onChange={(e) => setCategory(e.target.value)}
          className="rounded-md border border-line bg-panel px-3 py-2 text-sm"
        >
          <option value="">All categories</option>
          {categories(apps).map((c) => <option key={c}>{c}</option>)}
        </select>
      </div>
      {source.data?.problem && <div className="mt-4"><Alert tone="warn">{source.data.problem}</Alert></div>}
      {shown.length === 0 && !source.data?.problem && <p className="mt-8 text-sm text-muted">No apps match.</p>}
      <Grid>{shown.map((a) => <Card key={a.id} app={a} />)}</Grid>
    </>
  );
}

/** "refs/heads/main@sha1:0123456789…" → "main @ 0123456" */
const shortRevision = (r: string) =>
  r.replace(/^refs\/\w+\//, "").replace(/@sha\d+:([0-9a-f]{7}).*/, " @ $1");

function Card({ app }: { app: App }) {
  const install = useAction(() => api.install(app.id));
  return (
    <li className="flex flex-col rounded-lg border border-line bg-panel p-4">
      <div className="flex items-center gap-3">
        <Icon app={app} />
        <div className="min-w-0">
          <Link to={`/apps/${app.id}`} className="block truncate font-semibold hover:underline">{app.name}</Link>
          <span className="text-sm text-muted">{app.category}</span>
        </div>
      </div>
      <p className="my-4 flex-1 text-sm leading-relaxed text-muted">{app.description}</p>
      {install.error && <div className="mb-3"><Alert>{install.error.message}</Alert></div>}
      <div className="flex min-h-9 items-center gap-2">
        {isInstalled(app) ? (
          <Link to={`/apps/${app.id}`} className="hover:underline"><Status state={app.state} /></Link>
        ) : (
          <>
            <Button kind="primary" disabled={install.isPending} onClick={() => install.mutate()}>
              {app.retained ? "Reinstall" : "Install"}
            </Button>
            <Link
              to={`/apps/${app.id}?customise`}
              className="rounded-md border border-line px-3.5 py-1.5 text-sm font-medium hover:border-accent"
            >
              Customise
            </Link>
          </>
        )}
      </div>
    </li>
  );
}
