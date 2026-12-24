import { yaml } from "@codemirror/lang-yaml";
import { Compartment, EditorState } from "@codemirror/state";
import { oneDark } from "@codemirror/theme-one-dark";
import { EditorView } from "@codemirror/view";
import { basicSetup } from "codemirror";
import { useEffect, useRef } from "react";

interface Props {
  /** Initial text. Remount (change `key`) to load different text. */
  value: string;
  label: string;
  onChange?: (text: string) => void;
}

export function YamlEditor({ value, label, onChange }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const change = useRef(onChange);
  change.current = onChange;
  const initial = useRef(value);
  const readOnly = !onChange;

  useEffect(() => {
    const dark = window.matchMedia("(prefers-color-scheme: dark)");
    const theme = new Compartment();
    const current = () => (dark.matches ? oneDark : []);
    const view = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: initial.current,
        extensions: [
          basicSetup,
          yaml(),
          theme.of(current()),
          EditorState.tabSize.of(2),
          EditorState.readOnly.of(readOnly),
          EditorView.contentAttributes.of({ "aria-label": label }),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) change.current?.(u.state.doc.toString());
          }),
        ],
      }),
    });
    const onTheme = () => view.dispatch({ effects: theme.reconfigure(current()) });
    dark.addEventListener("change", onTheme);
    return () => {
      dark.removeEventListener("change", onTheme);
      view.destroy();
    };
  }, [label, readOnly]);

  return <div ref={host} className="h-full overflow-hidden" />;
}
