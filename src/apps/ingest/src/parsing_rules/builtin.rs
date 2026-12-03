//! 用规则目录生成内置解析规则，应用迁移时按固定标识安装。

use uuid::{Uuid, uuid};

/// 内置规则的嵌入资源和构造入口。
pub(crate) struct BuiltinRule {
    pub id: Uuid,
    pub name: &'static str,
    pub vendor_name: &'static str,
    pub product_name: &'static str,
    pub description: &'static str,
    pub protocol: &'static str,
    /// 从目录登记的解析方式及其资源构造运行定义。
    pub parser: fn() -> super::ParserDefinition,
    pub output_mappings: &'static str,
    pub samples: &'static [&'static str],
}

impl BuiltinRule {
    /// 构造供编译、试算和安装共用的规则定义。
    pub(crate) fn definition(&self) -> super::RuleDefinition {
        super::RuleDefinition {
            match_conditions: None,
            parser: (self.parser)(),
            additional_fields: vec![],
            event_contract_version: "v1".to_owned(),
            output_mappings: serde_json::from_str(self.output_mappings)
                .expect("generated built-in mappings must match the rule contract"),
        }
    }
}

include!("builtin.gen.rs");

#[cfg(test)]
mod tests {
    use crate::{
        ParseLimits, PreviewPhase,
        events::{Catalog, EventContext},
        parsing_rules::CompiledRule,
        render_sample,
    };
    use std::{num::NonZeroUsize, time::Duration};

    #[test]
    fn every_installed_rule_and_sample_produces_valid_ocsf_events() {
        let catalog = Catalog::embedded().unwrap();
        let mut limits = ParseLimits::for_message_limit(NonZeroUsize::new(65_536).unwrap());
        // 语料门禁验证每条规则的标准化结果，与 check-rule 使用同一有界执行时长。
        // 生产截止时间另由执行器测试与发布模式基准覆盖。
        limits.execution_time = Duration::from_secs(1);
        assert!(!super::RULES.is_empty());
        for entry in super::RULES {
            let rule = CompiledRule::compile(&entry.definition(), &catalog, limits)
                .unwrap_or_else(|error| panic!("Built-in rule {}: {error:?}", entry.id));
            for (index, sample) in entry.samples.iter().enumerate() {
                let context = EventContext {
                    input_id: "preview",
                    event_id: "",
                    vendor: entry.vendor_name,
                    product: entry.product_name,
                    rule: None,
                    received_at_ms: 1_787_000_000_000,
                };
                let result = render_sample(
                    &catalog,
                    &rule,
                    sample,
                    context,
                    index,
                    PreviewPhase::Events,
                );
                assert!(
                    result.diagnostics.is_empty() && !result.events.is_empty(),
                    "Built-in rule {} sample {}: {:?}",
                    entry.id,
                    index + 1,
                    result.diagnostics
                );
            }
        }
    }
}
