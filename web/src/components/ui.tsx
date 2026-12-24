import { type ButtonHTMLAttributes, type ReactNode, useEffect, useRef, useState } from "react";
import type { App, State } from "../api";

const states: Record<State, { label: string; color: string }> = {
  "not-installed": { label: "Not installed", color: "var(--idle)" },
  "setup-pending": { label: "Setup not finished", color: "var(--warn)" },
  progressing: { label: "Progressing", color: "var(--busy)" },
  healthy: { label: "Healthy", color: "var(--ok)" },
  failed: { label: "Failed", color: "var(--bad)" },
  paused: { label: "Paused", color: "var(--idle)" },
  uninstalling: { label: "Uninstalling", color: "var(--busy)" },
  "deleting-data": { label: "Deleting data", color: "var(--busy)" },
};

export const stateColor = (s: State) => states[s].color;

export function Status({ state }: { state: State }) {
  const busy = states[state].color === "var(--busy)";
  return (
    <span className="inline-flex items-center gap-2 text-sm font-medium whitespace-nowrap">
      <span
        className={`size-2.5 rounded-full ${busy ? "motion-safe:animate-pulse" : ""}`}
        style={{ background: states[state].color }}
      />
      {states[state].label}
    </span>
  );
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { kind?: "primary" | "plain" | "danger" };

export function Button({ kind = "plain", className = "", ...props }: ButtonProps) {
  const look = {
    primary: "bg-accent text-on-accent border-transparent hover:brightness-110",
    plain: "border-line bg-panel hover:border-accent",
    danger: "border-line bg-panel text-bad hover:border-bad",
  }[kind];
  return (
    <button
      type="button"
      {...props}
      className={`rounded-md border px-3.5 py-1.5 text-sm font-medium whitespace-nowrap disabled:opacity-50 ${look} ${className}`}
    />
  );
}

export function Alert({ children, tone = "bad" }: { children: ReactNode; tone?: "bad" | "warn" | "ok" }) {
  return (
    <div
      role={tone === "bad" ? "alert" : "status"}
      className="rounded-md border border-l-4 border-line bg-panel px-4 py-3 text-sm break-words whitespace-pre-wrap"
      style={{ borderLeftColor: `var(--${tone})` }}
    >
      {children}
    </div>
  );
}

export function Icon({ app, size = 44 }: { app: App; size?: number }) {
  const [broken, setBroken] = useState(false);
  const box = "shrink-0 rounded-lg object-contain";
  if (app.icon && !broken) {
    return <img src={app.icon} alt="" className={box} style={{ width: size, height: size }} onError={() => setBroken(true)} />;
  }
  return (
    <span
      aria-hidden
      className={`${box} grid place-items-center bg-accent text-lg font-semibold text-on-accent`}
      style={{ width: size, height: size }}
    >
      {app.name[0]?.toUpperCase()}
    </span>
  );
}

interface ConfirmProps {
  title: string;
  children: ReactNode;
  action: string;
  /** Text the user has to type before the action is enabled. */
  typeToConfirm?: string;
  onConfirm: () => void;
  onClose: () => void;
}

export function Confirm({ title, children, action, typeToConfirm, onConfirm, onClose }: ConfirmProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const [typed, setTyped] = useState("");
  useEffect(() => ref.current?.showModal(), []);
  return (
    <dialog
      ref={ref}
      onClose={onClose}
      aria-labelledby="confirm-title"
      className="m-auto w-full max-w-md rounded-lg border border-line bg-panel p-6 text-text backdrop:bg-black/50"
    >
      <h2 id="confirm-title" className="text-lg font-semibold">{title}</h2>
      <div className="mt-3 text-sm leading-relaxed text-muted">{children}</div>
      {typeToConfirm && (
        <label className="mt-4 block text-sm">
          Type <strong>{typeToConfirm}</strong> to confirm
          <input
            autoFocus
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            className="mt-1.5 w-full rounded-md border border-line bg-bg px-3 py-2"
          />
        </label>
      )}
      <div className="mt-6 flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button
          kind="danger"
          disabled={typeToConfirm !== undefined && typed !== typeToConfirm}
          onClick={() => {
            onConfirm();
            onClose();
          }}
        >
          {action}
        </Button>
      </div>
    </dialog>
  );
}
