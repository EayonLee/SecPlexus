import { z } from "zod";

import { pageSchema, request } from "../client";
import { parseEventResponse } from "./event-json";
import type { ParsingRuleBody, RulePreviewInput } from "./schemas";
import { zParsingRuleBody, zParsingRuleDetail, zParsingRuleSummary, zRulePreview } from "./schemas";

export const parsingRuleKey = ["ingest", "parsing-rules"] as const;

export function listParsingRulePage(
  params: {
    limit: number;
    offset?: number;
    q?: string;
    template?: boolean;
    ids?: string;
  },
  signal?: AbortSignal,
) {
  return request(
    { url: "/api/v1/ingest/parsing-rules", params, paramsSerializer: { indexes: null }, signal },
    pageSchema(zParsingRuleSummary),
  );
}

export const getParsingRule = (id: string, signal?: AbortSignal) =>
  request({ url: `/api/v1/ingest/parsing-rules/${encodeURIComponent(id)}`, signal }, zParsingRuleDetail);

// createParsingRule 新建解析规则；服务端会先编译，非法规则不会落库。
export async function createParsingRule(body: ParsingRuleBody, signal?: AbortSignal) {
  return request(
    { method: "POST", url: "/api/v1/ingest/parsing-rules", data: zParsingRuleBody.parse(body), signal },
    zParsingRuleDetail,
    201,
  );
}

// updateParsingRule 换规则内容；服务端会把版本自增。
export async function updateParsingRule(id: string, body: ParsingRuleBody, version: number, signal?: AbortSignal) {
  return request(
    { method: "PATCH", url: `/api/v1/ingest/parsing-rules/${encodeURIComponent(id)}`, params: { version }, data: zParsingRuleBody.parse(body), signal },
    zParsingRuleDetail,
  );
}

export async function deleteParsingRule({ id, version }: { id: string; version: number }) {
  await request({
    method: "DELETE", url: `/api/v1/ingest/parsing-rules/${encodeURIComponent(id)}`, params: { version },
  }, z.undefined(), 204);
}

export function previewParsingRule(body: RulePreviewInput, signal: AbortSignal) {
  return request({ method: "POST", url: "/api/v1/ingest/parsing-rules/preview", data: body, signal, transformResponse: parseEventResponse }, zRulePreview);
}

export function previewStoredParsingRule(id: string, version: number, signal: AbortSignal) {
  return request({
    url: `/api/v1/ingest/parsing-rules/${encodeURIComponent(id)}/preview`, params: { version }, signal, transformResponse: parseEventResponse,
  }, zRulePreview);
}
