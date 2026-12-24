import { Link } from "react-router";
import type { App } from "../api";
import { Icon, Status, stateColor } from "../components/ui";
import { isInstalled } from "../filter";
import { useApps } from "../queries";

export function AppsPage() {
  const apps = useApps();
  const installed = apps.filter(isInstalled);
  const retained = apps.filter((a) => a.retained);
  return (
    <>
      <h1 className="text-2xl font-semibold">Apps</h1>
      {installed.length === 0 ? (
        <div className="mt-6 rounded-lg border border-dashed border-line p-10 text-center">
          <p className="font-medium">Nothing installed yet</p>
          <p className="mt-1 text-sm text-muted">Pick something to host from the catalog.</p>
          <Link to="/catalog" className="mt-4 inline-block font-medium text-accent hover:underline">Browse the catalog</Link>
        </div>
      ) : (
        <Grid>{installed.map((a) => <Tile key={a.id} app={a} />)}</Grid>
      )}
      {retained.length > 0 && (
        <>
          <h2 className="mt-10 text-lg font-semibold">Uninstalled, data kept</h2>
          <Grid>{retained.map((a) => <Tile key={a.id} app={a} />)}</Grid>
        </>
      )}
    </>
  );
}

export const Grid = ({ children }: { children: React.ReactNode }) => (
  <ul className="mt-5 grid gap-4 sm:grid-cols-2 xl:grid-cols-3">{children}</ul>
);

function Tile({ app }: { app: App }) {
  const release = app.history?.[0];
  return (
    <li>
      <Link
        to={`/apps/${app.id}`}
        className="flex h-full flex-col gap-4 rounded-lg border border-l-4 border-line bg-panel p-4 hover:shadow-md"
        style={{ borderLeftColor: stateColor(app.state) }}
      >
        <div className="flex items-center gap-3">
          <Icon app={app} />
          <div className="min-w-0">
            <div className="truncate font-semibold">{app.name}</div>
            <Status state={app.state} />
          </div>
        </div>
        {release && (
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
            <dt className="text-muted">Chart</dt>
            <dd>{release.chartVersion}</dd>
            <dt className="text-muted">Deployed</dt>
            <dd>{new Date(release.deployed).toLocaleString()}</dd>
          </dl>
        )}
        {app.state === "failed" && <p className="line-clamp-2 text-sm text-bad">{app.message}</p>}
      </Link>
    </li>
  );
}
