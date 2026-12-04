"use client";

import { useEffect, useEffectEvent, useRef } from "react";

import { editor, languages, MarkerSeverity } from "monaco-editor";
import { useTheme } from "next-themes";

const language = "spx-vrl";

if (!languages.getLanguages().some(({ id }) => id === language)) {
  languages.register({ id: language });
  languages.setLanguageConfiguration(language, {
    comments: { lineComment: "#" },
    brackets: [
      ["{", "}"],
      ["[", "]"],
      ["(", ")"],
    ],
    autoClosingPairs: [
      { open: "{", close: "}" },
      { open: "[", close: "]" },
      { open: "(", close: ")" },
      { open: '"', close: '"' },
    ],
  });
  languages.setMonarchTokensProvider(language, {
    keywords: ["if", "else", "abort", "return", "true", "false", "null", "for", "break", "continue"],
    tokenizer: {
      root: [
        [/#.*$/, "comment"],
        [/[rs]'[^']*'/, "regexp"],
        [/"([^"\\]|\\.)*"/, "string"],
        [/[.%][a-zA-Z_][\w.]*/, "variable"],
        [/\d[\d_]*(?:\.\d[\d_]*)?/, "number"],
        [/[a-zA-Z_][\w]*(?=!?\()/, "type.identifier"],
        [/[a-zA-Z_][\w]*/, { cases: { "@keywords": "keyword", "@default": "identifier" } }],
        [/[{}()[\]]/, "@brackets"],
      ],
    },
  });
}

export function VrlCodeEditor({
  value,
  readOnly,
  label,
  diagnostics,
  focus,
  onChange,
}: {
  value: string;
  readOnly: boolean;
  label: string;
  diagnostics: { line: number; column: number; message: string }[];
  focus?: { line: number; column: number };
  onChange: (value: string) => void;
}) {
  const container = useRef<HTMLDivElement>(null);
  const instance = useRef<editor.IStandaloneCodeEditor>(null);
  const update = useEffectEvent(onChange);
  const initial = useEffectEvent(() => value);
  const { resolvedTheme } = useTheme();

  useEffect(() => {
    if (!container.current) return;
    self.MonacoEnvironment ??= {
      getWorker: () =>
        new Worker(new URL("monaco-editor/editor/editor.worker.js", import.meta.url), { type: "module" }),
    };
    const model = editor.createModel(initial(), language);
    const view = editor.create(container.current, {
      model,
      automaticLayout: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      wordWrap: "on",
      tabFocusMode: true,
      fontSize: 13,
      tabSize: 2,
    });
    instance.current = view;
    const changed = model.onDidChangeContent(() => update(model.getValue()));
    return () => {
      changed.dispose();
      view.dispose();
      model.dispose();
      instance.current = null;
    };
  }, []);

  useEffect(() => {
    const view = instance.current;
    const model = view?.getModel();
    if (!view || !model) return;
    if (model.getValue() !== value) model.setValue(value);
    view.updateOptions({ ariaLabel: label, readOnly });
  }, [label, readOnly, value]);

  useEffect(() => editor.setTheme(resolvedTheme === "dark" ? "vs-dark" : "vs"), [resolvedTheme]);

  useEffect(() => {
    const model = instance.current?.getModel();
    if (!model) return;
    editor.setModelMarkers(
      model,
      "ingest",
      diagnostics.map(({ line, column, message }) => {
        const row = Math.max(1, Math.min(line, model.getLineCount()));
        const start = Math.max(1, Math.min(column, model.getLineMaxColumn(row)));
        return {
          severity: MarkerSeverity.Error,
          message,
          startLineNumber: row,
          endLineNumber: row,
          startColumn: start,
          endColumn: Math.min(start + 1, model.getLineMaxColumn(row)),
        };
      }),
    );
  }, [diagnostics]);

  useEffect(() => {
    const view = instance.current;
    if (!view || !focus) return;
    const position = { lineNumber: focus.line, column: focus.column };
    view.revealPositionInCenter(position);
    view.setPosition(position);
    view.focus();
  }, [focus]);

  return <div ref={container} id="rule-vrl" className="h-64 min-w-0 overflow-hidden rounded-lg border border-input" />;
}
