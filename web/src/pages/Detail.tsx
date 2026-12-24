import { useState } from "react";
import { Link, useParams, useSearchParams } from "react-router";
import { type App, api } from "../api";
import { Alert, Button, Confirm, Icon, Status } from "../components/ui";
import { ValuesForm } from "../components/ValuesForm";
import { useAction, useApps } from "../queries";

export function DetailPage() {
  const { id } = useParams();
  const app = useApps().find((a) => a.id === id);
  if (!app) {
    return (
      <>
        <h1 className="text-2xl font-semibold">App not found</h1>
        <Link to="/catalog" className="mt-3 inline-block text-accent hover:underline">Browse the catalog</Link>
      </>
    );
  }
  return <Detail key={app.id} app={app} />;
}

function Detail({ app }: { app: App }) {
  const [params, setParams] = useSearchParams();
  const customise = params.has("customise");
  const [asking, setAsking] = useState<"uninstall" | "data" | null>(null);
  const install = useAction(() => api.install(app.id));
  const sync = useAction(() => api.reconcile(app.id));
  const uninstall = useAction(() => api.uninstall(app.id));
  const deleteData = useAction(() => api.deleteData(app.id));
  const error = install.error ?? sync.error ?? uninstall.error ?? deleteData.error;

  const absent = app.state === "not-installed";
  const running = ["healthy", "failed", "progressing", "paused"].includes(app.state);

  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-start gap-4">
        <Icon app={app} size={56} />
        <div className="min-w-0 flex-1 basis-72">
          <h1 className="text-2xl font-semibold">{app.name}</h1>
          <p className="mt-1 text-sm text-muted">{app.description}</p>
          <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1">
            <Status state={app.state} />
            {app.links?.map((l) => (
              <a key={l.url} href={l.url} target="_blank" rel="noreferrer" className="text-sm text-accent hover:underline">{l.name}</a>
            ))}
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          {absent && !customise && (
            <>
              <Button kind="primary" disabled={install.isPending} onClick={() => install.mutate()}>
                {app.retained ? "Reinstall with kept settings" : "Install with defaults"}
              </Button>
              <Button onClick={() => setParams({ customise: "" }, { replace: true })}>Customise first</Button>
            </>
          )}
          {absent && app.retained && <Button kind="danger" onClick={() => setAsking("data")}>Delete data</Button>}
          {running && <Button disabled={sync.isPending} onClick={() => sync.mutate()}>Sync</Button>}
          {(running || app.state === "setup-pending") && (
            <Button kind="danger" disabled={uninstall.isPending} onClick={() => setAsking("uninstall")}>Uninstall</Button>
          )}
        </div>
      </header>

      {error && <Alert>{error.message}</Alert>}
      {app.message && app.state !== "healthy" && (
        <Alert tone={app.state === "failed" ? "bad" : "warn"}>{app.message}</Alert>
      )}
      {app.state === "setup-pending" && (
        <Alert tone="warn">
          The install was interrupted before your values were stored, so the app has not started. Check the values below and finish the setup.
        </Alert>
      )}
      {absent && app.retained && !customise && (
        <Alert tone="warn">
          This app is uninstalled. Its settings and any remaining volumes are kept in the <strong>{app.id}</strong> namespace.
        </Alert>
      )}

      {/* The key keeps edits made before an install from leaking into the installed view. */}
      {(running || app.state === "setup-pending" || (absent && customise)) && (
        <ValuesForm
          key={running ? "edit" : "install"}
          app={app}
          install={!running}
          onInstalled={() => setParams({}, { replace: true })}
        />
      )}
      {app.history && app.history.length > 0 && <History app={app} />}

      {asking === "uninstall" && (
        <Confirm title={`Uninstall ${app.name}?`} action="Uninstall" onConfirm={() => uninstall.mutate()} onClose={() => setAsking(null)}>
          The app stops and is removed. Your settings and its namespace are kept, so you can reinstall later. Some charts
          delete their own volumes on uninstall, so back up anything important first.
        </Confirm>
      )}
      {asking === "data" && (
        <Confirm
          title={`Delete all data for ${app.name}?`}
          action="Delete data"
          typeToConfirm={app.id}
          onConfirm={() => deleteData.mutate()}
          onClose={() => setAsking(null)}
        >
          This deletes the <strong>{app.id}</strong> namespace with your settings, secrets and volumes. It cannot be undone.
        </Confirm>
      )}
    </div>
  );
}

function History({ app }: { app: App }) {
  return (
    <section>
      <h2 className="text-lg font-semibold">Release history</h2>
      <div className="mt-3 overflow-x-auto rounded-lg border border-line bg-panel">
        <table className="w-full text-left text-sm">
          <thead className="text-muted">
            <tr>{["Revision", "Status", "Chart", "App version", "Deployed"].map((h) => <th key={h} className="px-4 py-2 font-medium">{h}</th>)}</tr>
          </thead>
          <tbody>
            {app.history!.map((r) => (
              <tr key={r.version} className="border-t border-line">
                <td className="px-4 py-2">{r.version}</td>
                <td className="px-4 py-2">{r.status}</td>
                <td className="px-4 py-2">{r.chartVersion}</td>
                <td className="px-4 py-2">{r.appVersion}</td>
                <td className="px-4 py-2 whitespace-nowrap">{new Date(r.deployed).toLocaleString()}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
