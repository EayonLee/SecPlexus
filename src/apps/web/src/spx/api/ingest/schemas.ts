import { z } from "zod";

import { maxParsingRuleSamples, parsingRuleMetadata } from "./parsing-rule-validation";
import { inputProtocols } from "./protocol.gen";

export const zLiteral = z.discriminatedUnion("type", [
  z.object({ type: z.literal("string"), value: z.string() }),
  z.object({ type: z.literal("integer"), value: z.string() }),
  z.object({ type: z.literal("number"), value: z.string() }),
  z.object({ type: z.literal("boolean"), value: z.boolean() }),
]);

export const zFieldMapping = z.object({
  target_path: z.string(),
  source_path: z.string().nullish(),
  default: z.union([zLiteral, z.object({ type: z.literal("received_at") })]).nullish(),
});

export const zRuleDefinition = z.object({
  match_conditions: z
    .object({
      mode: z.enum(["all", "any"]),
      conditions: z.array(
        z.object({ operator: z.enum(["contains", "not_contains", "regex"]), values: z.array(z.string()) }),
      ),
    })
    .nullable(),
  parser: z.object({ type: z.literal("vrl"), source: z.string().min(1) }),
  additional_fields: z.array(z.object({ name: z.string(), value: zLiteral })),
  event_contract_version: z.string(),
  output_mappings: z.array(z.object({ class_uid: z.int(), fields: zFieldMapping.array() })),
});

export type RuleDefinition = z.infer<typeof zRuleDefinition>;
export type FieldMapping = z.infer<typeof zFieldMapping>;
export type LiteralValue = z.infer<typeof zLiteral>;
export type RulePreviewInput =
  | ({ phase: "match"; samples: string[] } & Pick<RuleDefinition, "match_conditions">)
  | ({ phase: "fields"; samples: string[] } & Pick<RuleDefinition, "match_conditions" | "parser" | "additional_fields">)
  | ({ phase: "events" } & Pick<ParsingRuleBody, "definition" | "samples" | "name" | "vendor_name" | "product_name">);

export const zParsingRule = z.object({
  vendor_name: z.string(),
  product_name: z.string(),
  id: z.string(),
  name: z.string(),
  version: z.number(),
  builtin: z.boolean(),
  input_protocol: z.enum(inputProtocols).nullish(),
  created_at: z.string(),
  updated_at: z.string(),
});

export type ApiParsingRule = z.infer<typeof zParsingRule>;

export const zParsingRuleSummary = zParsingRule.extend({
  description: z.string().nullable(),
  event_class_uids: z.int().array(),
});

export type ApiParsingRuleSummary = z.infer<typeof zParsingRuleSummary>;

export const zParsingRuleDetail = zParsingRuleSummary.omit({ event_class_uids: true }).extend({
  samples: z.array(z.string()).min(1).max(maxParsingRuleSamples),
  definition: zRuleDefinition,
});

export type ApiParsingRuleDetail = z.infer<typeof zParsingRuleDetail>;

export const zParsingRuleBody = parsingRuleMetadata
  .extend({
    definition: zRuleDefinition,
    samples: z.array(z.string().min(1)).min(1).max(maxParsingRuleSamples),
  })
  .strict();

export type ParsingRuleBody = z.infer<typeof zParsingRuleBody>;

export const zRulePreview = z.object({
  verified: z.boolean(),
  uncovered_class_uids: z.array(z.int()),
  invalid_field: z.string().nullish(),
  compile_diagnostics: z.array(z.object({ code: z.int(), line: z.int(), column: z.int(), message: z.string() })),
  samples: z.array(
    z.object({
      events: z.array(z.record(z.string(), z.unknown())),
      skipped: z.boolean(),
      candidates: z.array(
        z.object({
          index: z.int(),
          class_uid: z.int().nullable(),
          fields: z.array(z.object({ path: z.string(), value_type: z.string(), display: z.string() })),
        }),
      ),
      diagnostics: z.array(
        z.union([
          z.object({ code: z.string(), limit: z.int().optional(), actual: z.int().optional() }),
          z.object({ index: z.int(), issue: z.object({ code: z.string(), field: z.string().optional() }) }),
        ]),
      ),
    }),
  ),
});

export type RulePreview = z.infer<typeof zRulePreview>;

export const zRawRetention = z.object({
  enabled: z.boolean(),
  days: z.int().min(1).max(365),
  max_bytes: z
    .int()
    .min(1)
    .max(512 * 1024),
});

// zInput 描述接入点。字段与 ingest 管理 API 的响应一一对应。
export const zInput = z.object({
  raw_retention: zRawRetention.nullish(),
  vendor_name: z.string().nullable(),
  product_name: z.string().nullable(),
  id: z.string(),
  name: z.string(),
  protocol: z.enum(inputProtocols),
  parsing_rule_id: z.string().nullable(),
  syslog_port: z.number().nullable(),
  kafka_brokers: z.array(z.string()).nullable(),
  kafka_topic: z.string().nullable(),
  kafka_credential: z.string().nullish(),
  kafka_start_position: z.enum(["earliest", "since_created"]).nullish(),
  enabled: z.boolean(),
  revision: z.int().nonnegative().optional(),
  credential_generation: z.int().nonnegative().optional(),
  activation: z
    .object({
      state: z.enum(["applied", "applying", "failed", "unknown"]),
      reason: z
        .enum(["rule_invalid", "configuration_invalid", "credential_invalid", "kafka_position_unavailable"])
        .optional(),
    })
    .optional(),
  observations_ready: z.boolean().optional(),
  recent_diagnostics: z
    .array(
      z.object({
        id: z.uuid(),
        source_record_id: z.uuid(),
        received_at: z.int(),
        stage: z.string(),
        code: z.string(),
        raw_data_status: z.enum(["queued", "disabled", "size_exceeded"]),
      }),
    )
    .optional(),
  traffic_status: z.enum(["receiving", "unknown", "waiting", "quiet", "disabled"]).optional(),
  stats: z
    .object({
      received: z.number(),
      parse_failed: z.number(),
      discarded: z.number().optional(),
      skipped: z.number(),
      output_events: z.number(),
      last_received: z.string().nullable(),
      confirmed: z.number(),
      last_confirmed: z.string().nullish(),
      parsed: z.number(),
      partial: z.number(),
      unclassified: z.number(),
    })
    .optional(),
  created_at: z.string(),
  updated_at: z.string(),
});

export type ApiInput = z.infer<typeof zInput>;

// zCreateInputBody 是新建接入点的请求体。
const inputFields = {
  raw_retention: zRawRetention.optional(),
  name: z.string().trim().min(1).max(100),
  parsing_rule_id: z.string().optional(),
  expected_parsing_rule_version: z.int().positive().optional(),
};
export const zCreateInputBody = z.discriminatedUnion("protocol", [
  z.object({ ...inputFields, protocol: z.literal("http") }),
  z.object({ ...inputFields, protocol: z.literal("syslog"), syslog_port: z.int().min(1024).max(65535) }),
  z.object({
    ...inputFields,
    protocol: z.literal("kafka"),
    kafka_brokers: z.array(z.string().trim().min(1)).min(1),
    kafka_topic: z.string().trim().min(1).max(249),
    kafka_credential: z
      .string()
      .regex(/^[a-z][a-z0-9_-]{0,63}$/)
      .optional(),
    kafka_start_position: z.enum(["earliest", "since_created"]),
  }),
]);

export type CreateInputBody = z.infer<typeof zCreateInputBody>;

// zUpdateInputBody 是修改接入点的请求体；协议不可变，因此不在字段里。
export const zUpdateInputBody = z
  .object({
    name: z.string().min(1).max(100).optional(),
    enabled: z.boolean().optional(),
    parsing_rule_id: z.uuid().optional(),
    expected_parsing_rule_version: z.int().positive().optional(),
    unbind_parsing_rule: z.boolean().optional(),
    rotate_token: z.boolean().optional(),
    raw_retention: zRawRetention.optional(),
  })
  .strict()
  .refine(
    (value) =>
      value.name !== undefined ||
      value.enabled !== undefined ||
      value.parsing_rule_id !== undefined ||
      value.unbind_parsing_rule === true ||
      value.rotate_token === true ||
      value.raw_retention !== undefined,
  )
  .refine((value) => (value.parsing_rule_id !== undefined) === (value.expected_parsing_rule_version !== undefined), {
    path: ["expected_parsing_rule_version"],
  })
  .refine((value) => !(value.unbind_parsing_rule && value.parsing_rule_id), { path: ["parsing_rule_id"] });

export type UpdateInputBody = z.infer<typeof zUpdateInputBody>;

// zCreateInputResult 带回一次性明文令牌：服务端只存摘要，之后无从取回。
export const zCreateInputResult = z.object({
  input: zInput,
  token: z.string().optional(),
});

export type CreateInputResult = z.infer<typeof zCreateInputResult>;
