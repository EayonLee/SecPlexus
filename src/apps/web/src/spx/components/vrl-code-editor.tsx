"use client";

import { useCallback, useEffect, useEffectEvent, useRef } from "react";

import { cn } from "cn";
import { Maximize2Icon } from "lucide-react";
import { useTranslations } from "next-intl";
import { editor, languages, MarkerSeverity } from "monaco-editor";

import { Button } from "@/components/ui/button";
import { CodeBlockCopyButton } from "@/components/ui/code-block";
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { usePreferencesStore } from "@/stores/preferences/preferences-provider";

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
  className,
}: {
  value: string;
  readOnly: boolean;
  label: string;
  diagnostics: { line: number; column: number; message: string }[];
  focus?: { line: number; column: number };
  onChange?: (value: string) => void;
  className?: string;
}) {
  const t = useTranslations("RuleWorkbench");
  const inline = useRef<HTMLDivElement>(null);
  const host = useRef<HTMLDivElement>(null);
  const instance = useRef<editor.IStandaloneCodeEditor>(null);
  const update = useEffectEvent((next: string) => onChange?.(next));
  const theme = usePreferencesStore((state) => state.resolvedThemeMode === "dark" ? "vs-dark" : "vs");
  const initial = useEffectEvent(() => ({ value, readOnly, label, theme }));

  // Keep the same editor and model between views so cursor, scroll and undo survive.
  const attachExpanded = useCallback((target: HTMLDivElement | null) => {
    const parent = target ?? inline.current;
    if (parent && host.current) {
      parent.append(host.current);
      instance.current?.layout();
    }
  }, []);

  useEffect(() => {
    if (!inline.current) return;
    const mount = document.createElement("div");
    mount.className = "size-full";
    inline.current.append(mount);
    host.current = mount;
    self.MonacoEnvironment ??= {
      getWorker: () =>
        new Worker(new URL("monaco-editor/editor/editor.worker.js", import.meta.url), { type: "module" }),
    };
    const config = initial();
    const model = editor.createModel(config.value, language);
    const view = editor.create(mount, {
      model,
      theme: config.theme,
      ariaLabel: config.label,
      readOnly: config.readOnly,
      domReadOnly: config.readOnly,
      editContext: !config.readOnly,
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
      mount.remove();
      host.current = null;
      instance.current = null;
    };
  }, []);

  useEffect(() => {
    const view = instance.current;
    const model = view?.getModel();
    if (!view || !model) return;
    if (model.getValue() !== value) model.setValue(value);
    view.updateOptions({ ariaLabel: label, readOnly, domReadOnly: readOnly, editContext: !readOnly });
  }, [label, readOnly, value]);

  useEffect(() => editor.setTheme(theme), [theme]);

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

  const surface = (
    <div
      ref={inline}
      id="rule-vrl"
      className={cn("border-input h-64 min-w-0 overflow-hidden rounded-lg border", className)}
    />
  );
  if (readOnly) return surface;

  return (
    <Dialog>
      <div className="grid min-w-0 content-start gap-2">
        <div className="flex min-h-8 items-center justify-between gap-2">
          <h3 className="text-sm font-medium">{label}</h3>
          <div className="flex items-center gap-1">
            <CodeBlockCopyButton type="button" size="icon-sm" value={value} disabled={!value} />
            <DialogTrigger asChild>
              <Button type="button" variant="ghost" size="icon-sm" aria-label={t("expandScript")}>
                <Maximize2Icon />
              </Button>
            </DialogTrigger>
          </div>
        </div>
        {surface}
      </div>
      <DialogContent
        className="h-[min(80dvh,56rem)] grid-rows-[auto_minmax(0,1fr)] sm:max-w-[min(calc(100%-2rem),72rem)]"
        aria-describedby={undefined}
        onOpenAutoFocus={(event) => {
          if (!instance.current) return;
          event.preventDefault();
          instance.current.focus();
        }}
      >
        <DialogHeader className="flex min-h-8 flex-row items-center justify-between pr-8">
          <DialogTitle>{label}</DialogTitle>
          <CodeBlockCopyButton type="button" size="icon-sm" value={value} disabled={!value} />
        </DialogHeader>
        <div ref={attachExpanded} className="border-input min-w-0 overflow-hidden rounded-lg border" />
      </DialogContent>
    </Dialog>
  );
}
