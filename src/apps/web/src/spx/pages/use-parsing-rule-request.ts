"use client";

import { useEffect, useRef, useState } from "react";

import { skipToken, useQuery } from "@tanstack/react-query";

import { parsingRuleKey, previewStoredParsingRule } from "@/spx/api/ingest/parsing-rules";
import type { ApiParsingRuleDetail } from "@/spx/api/ingest/schemas";

export function useStoredRulePreview(rule: ApiParsingRuleDetail | undefined, enabled = true) {
  return useQuery({
    queryKey: [...parsingRuleKey, "preview", rule?.id, rule?.version],
    queryFn: rule ? ({ signal }) => previewStoredParsingRule(rule.id, rule.version, signal) : skipToken,
    enabled: enabled && !!rule?.samples?.length,
  });
}

type ParsingRuleRequestState<T> = {
  key?: string;
  data?: T;
  error?: unknown;
  isPending?: boolean;
};

// 未保存的试算请求和响应只由当前编辑会话持有。
export function useParsingRuleRequest<T>(currentKey: string) {
  const active = useRef<{ key: string; controller: AbortController } | null>(null);
  const [state, setState] = useState<ParsingRuleRequestState<T>>({});

  useEffect(() => () => active.current?.controller.abort(), []);
  useEffect(() => {
    const pending = active.current;
    if (pending && pending.key !== currentKey) {
      pending.controller.abort();
      active.current = null;
    }
  }, [currentKey]);

  function reset() {
    active.current?.controller.abort();
    active.current = null;
    setState({});
  }

  async function run(key: string, send: (signal: AbortSignal) => Promise<T>, onError?: (error: unknown) => void) {
    active.current?.controller.abort();
    const controller = new AbortController();
    active.current = { key, controller };
    setState({ key, isPending: true });
    try {
      const data = await send(controller.signal);
      if (controller.signal.aborted) return;
      setState({ key, data });
      return data;
    } catch (error) {
      if (!controller.signal.aborted) {
        if (error instanceof Error && error.name === "AbortError") {
          setState({});
          return;
        }
        setState({ key, error });
        onError?.(error);
      }
    } finally {
      if (active.current?.controller === controller) active.current = null;
    }
  }

  const current = state.key === currentKey ? state : {};
  return {
    data: current.data,
    error: current.error,
    isError: current.error !== undefined,
    isPending: current.isPending ?? false,
    isStale: state.data !== undefined && state.key !== currentKey,
    reset,
    run,
  };
}
