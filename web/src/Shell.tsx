import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, Suspense, useEffect, useState } from "react";
import { NavLink, Outlet } from "react-router";
import { ApiError, api } from "./api";
import { Alert, Button } from "./components/ui";
import { appsQuery } from "./queries";

export function Shell() {
  const client = useQueryClient();
  const apps = useQuery(appsQuery);
  const loggedOut = apps.error instanceof ApiError && apps.error.status === 401;
  const ready = apps.data !== undefined && !loggedOut;

  useEffect(() => {
    if (!ready) return;
    const refresh = () => client.invalidateQueries({ queryKey: ["apps"] });
    const events = new EventSource("/api/events");
    events.onmessage = refresh;
    // Catch up on anything missed while disconnected, and notice expired sessions.
    events.onerror = refresh;
    return () => events.close();
  }, [ready, client]);

  if (loggedOut) return <Login />;
  if (!apps.data) {
    return (
      <main className="mx-auto max-w-lg p-10">
        {apps.error ? <Alert>{apps.error.message}</Alert> : <p className="text-muted">Loading…</p>}
      </main>
    );
  }
  const logout = async () => {
    await api.logout();
    client.clear();
    window.location.assign("/");
  };
  return (
    <div className="min-h-screen md:flex">
      <nav className="flex items-center gap-1 bg-[#0d2b2e] p-3 text-[#d5e5e5] md:sticky md:top-0 md:h-screen md:w-52 md:flex-col md:items-stretch">
        <div className="mr-auto flex items-center gap-2.5 px-2 py-1 font-semibold whitespace-nowrap text-white md:mr-0 md:mb-5">
          <img src="/favicon.svg" alt="" className="size-7" />
          dougie-kube
        </div>
        <Tab to="/">Apps</Tab>
        <Tab to="/catalog">Catalog</Tab>
        <button type="button" onClick={logout} className="rounded-md px-2 py-2 text-left text-sm whitespace-nowrap md:px-3 hover:bg-white/10 md:mt-auto">
          Log out
        </button>
      </nav>
      <main className="mx-auto w-full max-w-6xl min-w-0 flex-1 p-5 md:p-8">
        <Suspense fallback={<p className="text-muted">Loading…</p>}>
          <Outlet />
        </Suspense>
      </main>
    </div>
  );
}

const Tab = ({ to, children }: { to: string; children: string }) => (
  <NavLink
    to={to}
    end
    className={({ isActive }) => `rounded-md px-2 py-2 text-sm font-medium md:px-3 ${isActive ? "bg-white/15 text-white" : "hover:bg-white/10"}`}
  >
    {children}
  </NavLink>
);

function Login() {
  const client = useQueryClient();
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.login(password);
      await client.resetQueries();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <main className="grid min-h-screen place-items-center p-5">
      <form onSubmit={submit} className="w-full max-w-sm space-y-4 rounded-lg border border-line bg-panel p-7">
        <div className="flex items-center gap-3">
          <img src="/favicon.svg" alt="" className="size-9" />
          <h1 className="text-xl font-semibold">dougie-kube</h1>
        </div>
        <label className="block text-sm">
          Admin password
          <input
            type="password"
            autoComplete="current-password"
            autoFocus
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="mt-1.5 w-full rounded-md border border-line bg-bg px-3 py-2"
          />
        </label>
        {error && <Alert>{error}</Alert>}
        <Button type="submit" kind="primary" disabled={busy} className="w-full">Log in</Button>
      </form>
    </main>
  );
}
