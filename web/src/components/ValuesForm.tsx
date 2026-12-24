import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useBlocker } from "react-router";
import { ApiError, type App, api, type StoredValues } from "../api";
import { Alert, Button } from "./ui";
import { YamlEditor } from "./YamlEditor";

interface Props {
  app: App;
  /** Install (or finish installing) the app with these values instead of just saving them. */
  install?: boolean;
  onInstalled?: () => void;
}

export function ValuesForm(props: Props) {
  const query = useQuery({
    queryKey: ["values", props.app.id],
    queryFn: () => api.values(props.app.id),
    // Never refetch behind the user's back: they may be typing.
    staleTime: Infinity,
    gcTime: 0,
  });
  if (query.error) return <Alert>{query.error.message}</Alert>;
  if (!query.data) return <p className="text-sm text-muted">Loading values…</p>;
  return <Form key={query.dataUpdatedAt} {...props} stored={query.data} />;
}

const tabs = { overrides: "Overrides", secrets: "Secret values" } as const;
type Tab = keyof typeof tabs;

function Form({ app, install, onInstalled, stored }: Props & { stored: StoredValues }) {
  const client = useQueryClient();
  const [tab, setTab] = useState<Tab>("overrides");
  const [base, setBase] = useState(stored);
  const [text, setText] = useState({ overrides: stored.overrides, secrets: stored.secrets });
  const dirty = text.overrides !== base.overrides || text.secrets !== base.secrets;

  const save = useMutation({
    mutationFn: async () => {
      const values = { ...text, overridesVersion: base.overridesVersion, secretsVersion: base.secretsVersion };
      if (install) {
        await api.install(app.id, values);
        return null;
      }
      return api.saveValues(app.id, values);
    },
    onSuccess: (saved) => {
      if (saved) setBase(saved);
      else setBase((b) => ({ ...b, ...text }));
      client.invalidateQueries({ queryKey: ["apps"] });
      if (!saved) onInstalled?.();
    },
  });

  const blocked = dirty && !save.isPending;
  const blocker = useBlocker(({ currentLocation, nextLocation }) =>
    blocked && currentLocation.pathname !== nextLocation.pathname);
  useEffect(() => {
    if (blocker.state !== "blocked") return;
    if (window.confirm("Discard your unsaved changes?")) blocker.proceed();
    else blocker.reset();
  }, [blocker]);
  useEffect(() => {
    if (!blocked) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [blocked]);

  const stale = save.error instanceof ApiError && save.error.status === 409;
  const label = install
    ? save.isPending ? "Installing…" : app.state === "setup-pending" ? "Finish setup" : "Install"
    : save.isPending ? "Saving…" : "Save and apply";

  return (
    <section className="space-y-3">
      <div className="grid gap-4 lg:grid-cols-2">
        <Pane title={<h3 className="py-2 text-sm font-medium">Defaults <span className="font-normal text-muted">(read-only)</span></h3>}>
          <YamlEditor value={base.defaults} label="Default values" />
        </Pane>
        <Pane
          title={
            <div role="tablist" className="flex gap-4">
              {(Object.keys(tabs) as Tab[]).map((t) => (
                <button
                  key={t}
                  type="button"
                  role="tab"
                  aria-selected={tab === t}
                  onClick={() => setTab(t)}
                  className={`border-b-2 py-2 text-sm font-medium ${tab === t ? "border-accent" : "border-transparent text-muted hover:text-text"}`}
                >
                  {tabs[t]}
                  {text[t] !== base[t] && <span title="Unsaved changes" className="text-warn"> •</span>}
                </button>
              ))}
            </div>
          }
        >
          <YamlEditor key={tab} value={text[tab]} label={tabs[tab]} onChange={(v) => setText((old) => ({ ...old, [tab]: v }))} />
        </Pane>
      </div>
      <p className="text-sm text-muted">
        {tab === "overrides"
          ? "Add only the settings you want to change, using the same structure as the defaults."
          : "For passwords and tokens. Same structure as the defaults, stored in a Kubernetes Secret. These win over Overrides."}
      </p>
      {save.error && (
        <Alert>
          {save.error.message}
          {stale && !install && (
            <Button className="mt-2 block" onClick={() => client.invalidateQueries({ queryKey: ["values", app.id] })}>
              Discard my edits and reload
            </Button>
          )}
        </Alert>
      )}
      {app.state === "paused" && <Alert tone="warn">This app is paused. Saved changes apply once Flux is resumed.</Alert>}
      <div className="flex items-center gap-3">
        <Button kind="primary" disabled={save.isPending || (!install && !dirty)} onClick={() => save.mutate()}>
          {label}
        </Button>
        {save.isSuccess && !dirty && !install && app.state !== "failed" && <span role="status" className="text-sm text-muted">Saved. Flux is applying the change.</span>}
      </div>
    </section>
  );
}

function Pane({ title, children }: { title: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex h-[26rem] min-w-0 flex-col overflow-hidden rounded-lg border border-line bg-panel">
      <div className="border-b border-line px-4">{title}</div>
      <div className="min-h-0 flex-1">{children}</div>
    </div>
  );
}
