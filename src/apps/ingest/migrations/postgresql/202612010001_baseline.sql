-- +goose Up
CREATE SCHEMA IF NOT EXISTS ingest;

CREATE TABLE ingest.parsing_rules (
    id uuid PRIMARY KEY,
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 100),
    name_normalized text GENERATED ALWAYS AS (lower(btrim(name))) STORED UNIQUE,
    vendor_name text NOT NULL CHECK (char_length(btrim(vendor_name)) BETWEEN 1 AND 120),
    product_name text NOT NULL CHECK (char_length(btrim(product_name)) BETWEEN 1 AND 120),
    description text CHECK (char_length(description) <= 1000),
    builtin boolean NOT NULL DEFAULT false,
    input_protocol text CHECK (input_protocol IN ('http', 'syslog', 'kafka')),
    rule_definition jsonb NOT NULL CHECK ((
        jsonb_typeof(rule_definition) = 'object'
        AND jsonb_typeof(rule_definition->'parser') = 'object'
        AND rule_definition #>> '{parser,type}' = 'vrl'
        AND jsonb_typeof(rule_definition #> '{parser,source}') = 'string'
        AND length(btrim(rule_definition #>> '{parser,source}')) > 0
        AND jsonb_typeof(rule_definition->'output_mappings') = 'array'
        AND (CASE WHEN jsonb_typeof(rule_definition->'output_mappings') = 'array'
                  THEN jsonb_array_length(rule_definition->'output_mappings') BETWEEN 1 AND 32 ELSE false END)
        AND rule_definition->>'event_contract_version' = 'v1'
    ) IS TRUE),
    samples text[] NOT NULL CHECK (cardinality(samples) BETWEEN 1 AND 50 AND array_position(samples, NULL) IS NULL),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (builtin OR input_protocol IS NULL)
);
COMMENT ON TABLE ingest.parsing_rules IS '解析策略及字段映射的定义，以及一组代表性样例';
COMMENT ON COLUMN ingest.parsing_rules.id IS '规则标识';
COMMENT ON COLUMN ingest.parsing_rules.name IS '规则显示名称，去除首尾空白后最多 100 字';
COMMENT ON COLUMN ingest.parsing_rules.name_normalized IS '名称的大小写无关唯一键';
COMMENT ON COLUMN ingest.parsing_rules.vendor_name IS '设备厂商，最多 120 字';
COMMENT ON COLUMN ingest.parsing_rules.product_name IS '设备产品，最多 120 字';
COMMENT ON COLUMN ingest.parsing_rules.description IS '规则描述，最多 1000 字';
COMMENT ON COLUMN ingest.parsing_rules.builtin IS '安装提供的只读规则';
COMMENT ON COLUMN ingest.parsing_rules.input_protocol IS '内置模板适用协议，空值表示不限制';
COMMENT ON COLUMN ingest.parsing_rules.rule_definition IS '编译前的规则定义，包含解析器、补充字段和输出映射';
COMMENT ON COLUMN ingest.parsing_rules.samples IS '按编辑顺序保存的样例，1 至 50 条';
COMMENT ON COLUMN ingest.parsing_rules.version IS '乐观并发版本，从 1 开始';
COMMENT ON COLUMN ingest.parsing_rules.created_at IS '创建时间，UTC';
COMMENT ON COLUMN ingest.parsing_rules.updated_at IS '最后更新时间，UTC';

CREATE TABLE ingest.inputs (
    id uuid PRIMARY KEY,
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 100),
    name_normalized text GENERATED ALWAYS AS (lower(btrim(name))) STORED UNIQUE,
    protocol text NOT NULL CHECK (protocol IN ('http', 'syslog', 'kafka')),
    parsing_rule_id uuid REFERENCES ingest.parsing_rules(id) ON DELETE RESTRICT,
    configuration jsonb NOT NULL CHECK (jsonb_typeof(configuration) = 'object'),
    enabled boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    credential_generation bigint NOT NULL DEFAULT 1 CHECK (credential_generation > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT enabled OR parsing_rule_id IS NOT NULL),
    CHECK (protocol <> 'kafka' OR COALESCE(configuration->>'start_position' IN ('earliest', 'since_created'), false)),
    CHECK (NOT configuration ? 'credential' OR
        (protocol = 'kafka' AND COALESCE(configuration->>'credential' ~ '^[a-z][a-z0-9_-]{0,63}$', false)))
);
CREATE UNIQUE INDEX inputs_enabled_syslog_port_idx ON ingest.inputs ((configuration->>'port'))
    WHERE enabled AND protocol = 'syslog';
CREATE INDEX inputs_rule_idx ON ingest.inputs(parsing_rule_id) WHERE parsing_rule_id IS NOT NULL;
COMMENT ON TABLE ingest.inputs IS '控制设备接收的协议配置。停用接入可处于未绑定状态';
COMMENT ON COLUMN ingest.inputs.id IS '来源标识，已归档 Event 使用同一标识';
COMMENT ON COLUMN ingest.inputs.name IS '来源显示名称，去除首尾空白后最多 100 字';
COMMENT ON COLUMN ingest.inputs.name_normalized IS '名称的大小写无关唯一键';
COMMENT ON COLUMN ingest.inputs.protocol IS 'HTTP、Syslog 或 Kafka，创建时指定';
COMMENT ON COLUMN ingest.inputs.parsing_rule_id IS '接入使用的单条解析规则';
COMMENT ON COLUMN ingest.inputs.configuration IS '协议参数。Kafka 只保存凭据引用，HTTP 只保存令牌摘要';
COMMENT ON COLUMN ingest.inputs.enabled IS '是否应启动接收';
COMMENT ON COLUMN ingest.inputs.revision IS '接入配置修订，从 1 开始';
COMMENT ON COLUMN ingest.inputs.credential_generation IS 'HTTP 令牌代次，仅轮换时递增';
COMMENT ON COLUMN ingest.inputs.created_at IS '创建时间，UTC';
COMMENT ON COLUMN ingest.inputs.updated_at IS '最后更新时间，UTC';

CREATE TABLE ingest.kafka_partition_heads (
    input_id uuid NOT NULL,
    partition integer NOT NULL CHECK (partition >= 0),
    topic_id uuid NOT NULL,
    first_offset bigint NOT NULL CHECK (first_offset >= 0),
    prepared_through bigint NOT NULL CHECK (prepared_through >= first_offset),
    prepared_received_at timestamptz NOT NULL,
    PRIMARY KEY (input_id, partition)
);
COMMENT ON TABLE ingest.kafka_partition_heads IS 'Kafka 分区的主题标识和执行配置准备水位';
COMMENT ON COLUMN ingest.kafka_partition_heads.input_id IS 'Kafka 来源标识';
COMMENT ON COLUMN ingest.kafka_partition_heads.partition IS '非负分区编号';
COMMENT ON COLUMN ingest.kafka_partition_heads.topic_id IS 'Kafka 分配的主题 UUID，区分同名重建';
COMMENT ON COLUMN ingest.kafka_partition_heads.first_offset IS '此分区首次准备的有效位点';
COMMENT ON COLUMN ingest.kafka_partition_heads.prepared_through IS '已锁定执行配置的最高位点，含该位点';
COMMENT ON COLUMN ingest.kafka_partition_heads.prepared_received_at IS '最高已准备位点的首次平台接收时间，UTC，用于重试及留存期限';

CREATE TABLE ingest.kafka_execution_boundaries (
    input_id uuid NOT NULL,
    partition integer NOT NULL CHECK (partition >= 0),
    first_offset bigint NOT NULL CHECK (first_offset >= 0),
    source_revision bigint NOT NULL CHECK (source_revision > 0),
    source_name text NOT NULL,
    vendor_name text NOT NULL,
    product_name text NOT NULL,
    parsing_rule_id uuid NOT NULL,
    parsing_rule_version bigint NOT NULL CHECK (parsing_rule_version > 0),
    parsing_rule_name text NOT NULL CHECK (length(btrim(parsing_rule_name)) > 0),
    rule_definition jsonb NOT NULL CHECK (jsonb_typeof(rule_definition) = 'object'),
    execution_contract text NOT NULL CHECK (execution_contract = 'rule-v1'),
    raw_retention jsonb NOT NULL CHECK (jsonb_typeof(raw_retention) IN ('object', 'null')),
    PRIMARY KEY (input_id, partition, first_offset),
    FOREIGN KEY (input_id, partition) REFERENCES ingest.kafka_partition_heads(input_id, partition)
);
COMMENT ON TABLE ingest.kafka_execution_boundaries IS '按 Kafka 分区及位点保存不可变的解析规则执行快照';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.input_id IS 'Kafka 来源标识';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.partition IS '非负分区编号';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.first_offset IS '采用本快照的首个位点，含该位点';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.source_revision IS '采用的来源修订';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.source_name IS '采用时来源名称';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.vendor_name IS '采用时设备厂商';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.product_name IS '采用时设备产品';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.parsing_rule_id IS '采用的规则标识，允许规则随后删除';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.parsing_rule_version IS '采用的规则版本';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.parsing_rule_name IS '执行时采用的规则名称';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.rule_definition IS '执行时采用的完整规则配置';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.execution_contract IS '采用的执行契约版本';
COMMENT ON COLUMN ingest.kafka_execution_boundaries.raw_retention IS '采用时的合法原文字节保留策略，JSON null 表示关闭';

CREATE TABLE ingest.audit_outbox (
    id uuid PRIMARY KEY,
    event jsonb NOT NULL CHECK (jsonb_typeof(event) = 'object' AND COALESCE(event->>'request_id', '') <> ''),
    queued_at timestamptz NOT NULL DEFAULT now(),
    rejected_at timestamptz
);
CREATE INDEX audit_outbox_pending_idx ON ingest.audit_outbox(queued_at, id) WHERE rejected_at IS NULL;
COMMENT ON TABLE ingest.audit_outbox IS '与管理变更同事务写入，等待投递 IAM 的审计事实';
COMMENT ON COLUMN ingest.audit_outbox.id IS 'IAM 审计的去重标识';
COMMENT ON COLUMN ingest.audit_outbox.event IS '审计事实 JSON，只包含允许的审计字段';
COMMENT ON COLUMN ingest.audit_outbox.queued_at IS '首次入队时间，UTC';
COMMENT ON COLUMN ingest.audit_outbox.rejected_at IS 'IAM 拒绝的时间，空值表示待投递';
