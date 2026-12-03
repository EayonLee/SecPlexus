//! 依据版本化 OCSF 目录校验候选及生成平台上下文。

use std::collections::BTreeMap;
use std::net::IpAddr;

use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

/// Ingest 启用的 OCSF 类、字段和本地约束定义。
#[derive(Deserialize)]
pub struct Catalog {
    contract_version: String,
    ocsf_version: String,
    classes: Vec<Class>,
}

#[derive(Deserialize)]
struct Class {
    class_uid: i64,
    category_uid: i64,
    #[serde(default)]
    deprecated: bool,
    fields: Vec<Field>,
    #[serde(default)]
    constraints: Vec<Constraint>,
    #[serde(default)]
    http_method_activities: BTreeMap<String, i64>,
    #[serde(default)]
    profile_roots: BTreeMap<String, Vec<String>>,
}

#[derive(Deserialize)]
struct Field {
    #[serde(default)]
    path: String,
    #[serde(default)]
    owner: String,
    #[serde(default)]
    requirement: String,
    logical_type: String,
    json_type: String,
    #[serde(default)]
    array: bool,
    #[serde(rename = "enum", default)]
    values: Vec<EnumValue>,
    #[serde(default)]
    string_enum: Vec<String>,
    integer_range: Option<IntegerRange>,
    #[serde(default)]
    members: BTreeMap<String, Field>,
    #[serde(default)]
    member_constraints: Vec<Constraint>,
}

#[derive(Deserialize)]
struct EnumValue {
    value: i64,
}

#[derive(Deserialize)]
struct IntegerRange {
    min: i64,
    max: i64,
}

#[derive(Deserialize)]
struct Constraint {
    paths: Vec<String>,
    when: Option<String>,
    mode: ConstraintMode,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
enum ConstraintMode {
    AtLeastOne,
    JustOne,
}

/// 产生本事件时固定下来的解析规则身份。
#[derive(Clone, Copy)]
pub struct RuleProvenance<'a> {
    /// 规则快照中的显示名。
    pub name: &'a str,
    /// 规则稳定 ID，未保存草稿尚无 ID。
    pub id: Option<uuid::Uuid>,
    /// 实际执行的规则版本，未保存草稿尚无版本。
    pub version: Option<i64>,
}

/// 规范化时由接入通道提供的平台字段。
#[derive(Clone, Copy)]
pub struct EventContext<'a> {
    /// 当前数据接入 UUID。
    pub input_id: &'a str,
    /// 当前输出候选的稳定 UUID。
    pub event_id: &'a str,
    /// 日志厂商显示名。
    pub vendor: &'a str,
    /// 日志产品显示名。
    pub product: &'a str,
    /// 由平台填写的规则来源。
    pub rule: Option<RuleProvenance<'a>>,
    /// 平台接收时间，UTC Unix 毫秒。
    pub received_at_ms: i64,
}

/// 不合格的候选及其具体字段。
#[derive(Debug, PartialEq, Eq, Serialize)]
#[serde(tag = "code", content = "field", rename_all = "snake_case")]
pub enum EventError {
    /// 候选根值必须为对象。
    InvalidCandidate,
    /// 同一源字段由脚本和规则补充字段同时提供。
    FieldConflict(String),
    /// 事件类不在当前启用目录内。
    UnknownClass,
    /// 脚本试图写入平台生成的保留字段。
    ReservedField(String),
    /// 缺少当前事件类必填字段。
    MissingField(String),
    /// 字段值不满足目录类型、枚举或约束。
    InvalidField(String),
}

impl Catalog {
    /// 从随二进制发布的权威目录构造运行时验证器。
    pub fn embedded() -> Result<Self, serde_json::Error> {
        serde_json::from_str(include_str!("../schema/events/catalog.json"))
    }

    pub(crate) fn contract_version(&self) -> &str {
        &self.contract_version
    }

    pub(crate) fn supports_class(&self, class_uid: i64) -> bool {
        self.classes
            .iter()
            .any(|class| class.class_uid == class_uid && !class.deprecated)
    }

    pub(crate) fn allows_mapping(&self, class_uid: i64, path: &str) -> bool {
        self.mapping_field(class_uid, path).is_some()
    }

    pub(crate) fn valid_mapping(&self, class_uid: i64, path: &str, value: &Value) -> bool {
        self.mapping_field(class_uid, path)
            .is_some_and(|field| field.valid(value))
    }

    fn mapping_field(&self, class_uid: i64, path: &str) -> Option<&Field> {
        self.classes
            .iter()
            .find(|class| class.class_uid == class_uid && !class.deprecated)?
            .fields
            .iter()
            .find(|field| {
                field.path == path
                    && (field.owner == "mapping" || matches!(path, "time" | "severity_id"))
            })
    }

    pub(crate) fn validates_archive_event(&self, event: &Value) -> bool {
        let (Some(uid), Some(activity)) =
            (event["class_uid"].as_i64(), event["activity_id"].as_i64())
        else {
            return false;
        };
        let Some(class) = self
            .classes
            .iter()
            .find(|class| class.class_uid == uid && !class.deprecated)
        else {
            return false;
        };
        let metadata = &event["metadata"];
        let spx = &metadata["spx"];
        event["category_uid"].as_i64() == Some(class.category_uid)
            && uid
                .checked_mul(100)
                .and_then(|prefix| prefix.checked_add(activity))
                == event["type_uid"].as_i64()
            && metadata["version"].as_str() == Some(&self.ocsf_version)
            && spx["contract_version"].as_str() == Some(&self.contract_version)
            && ["name", "vendor_name"].into_iter().all(|key| {
                metadata["product"][key]
                    .as_str()
                    .is_some_and(|text| !text.trim().is_empty())
            })
            && http_activity(event, class).is_none_or(|expected| activity == expected)
            && validate_event_fields(event, class).is_ok()
    }

    /// 只导出事件类声明的 OCSF 内容，保留实际报告产品和转换记录。
    pub fn export_ocsf(&self, mut event: Value) -> Result<Value, EventError> {
        let class = self
            .classes
            .iter()
            .find(|class| event["class_uid"].as_i64() == Some(class.class_uid) && !class.deprecated)
            .ok_or(EventError::UnknownClass)?;
        let document = event.as_object_mut().ok_or(EventError::InvalidCandidate)?;
        document.retain(|key, _| {
            class
                .fields
                .iter()
                .any(|field| field.path.split('.').next() == Some(key.as_str()))
        });
        if let Some(metadata) = document.get_mut("metadata").and_then(Value::as_object_mut) {
            metadata.retain(|key, _| {
                key != "spx"
                    && class.fields.iter().any(|field| {
                        field
                            .path
                            .strip_prefix("metadata.")
                            .and_then(|path| path.split('.').next())
                            == Some(key.as_str())
                    })
            });
        }
        Ok(event)
    }

    /// 校验类和字段，补充由平台派生的标识、版本与接收上下文。
    pub fn normalize(
        &self,
        mut event: Value,
        context: EventContext<'_>,
    ) -> Result<Value, EventError> {
        if !event.is_object() {
            return Err(EventError::InvalidCandidate);
        }
        let uid = event["class_uid"].as_i64().ok_or_else(|| {
            if event.get("class_uid").is_some() {
                EventError::InvalidField("class_uid".into())
            } else {
                EventError::MissingField("class_uid".into())
            }
        })?;
        let class = self
            .classes
            .iter()
            .find(|class| class.class_uid == uid && !class.deprecated)
            .ok_or(EventError::UnknownClass)?;
        for path in [
            "category_uid",
            "type_uid",
            "metadata.uid",
            "metadata.spx",
            "metadata.product",
            "metadata.version",
            "metadata.profiles",
            "metadata.transformation_info_list",
            "raw_data",
        ] {
            if value_at(&event, path).is_some() {
                return Err(EventError::ReservedField(path.into()));
            }
        }

        if let Some(metadata) = event.get("metadata") {
            let fields = metadata
                .as_object()
                .ok_or_else(|| EventError::InvalidField("metadata".into()))?;
            for key in fields.keys() {
                let path = format!("metadata.{key}");
                if !self.allows_mapping(uid, &path) {
                    return Err(EventError::ReservedField(path));
                }
            }
        }
        if let Some(expected) = http_activity(&event, class) {
            let activity = event.get("activity_id").unwrap_or(&Value::Null);
            if event.get("activity_id").is_none() || activity.as_i64() == Some(0) {
                event["activity_id"] = json!(expected);
            } else if activity.as_i64() != Some(expected) {
                return Err(EventError::InvalidField("activity_id".into()));
            }
        }

        validate_event_fields(&event, class)?;
        let activity = event["activity_id"]
            .as_i64()
            .ok_or_else(|| EventError::MissingField("activity_id".into()))?;
        event["category_uid"] = json!(class.category_uid);
        event["type_uid"] = json!(uid * 100 + activity);
        let source_metadata = event.get("metadata").and_then(Value::as_object).cloned();
        event["metadata"] = json!({
            "uid": context.event_id,
            "version": self.ocsf_version,
            "product": {"name": context.product, "vendor_name": context.vendor},
            "spx": {
                "input_id": context.input_id,
                "contract_version": self.contract_version,
                "received_at": context.received_at_ms,
                "parse.outcome": "ok",
            },
        });
        if let Some(source_metadata) = source_metadata {
            for (key, value) in source_metadata {
                event["metadata"][key] = value;
            }
        }
        if let Some(rule) = context.rule {
            let mut transformation = json!({
                "name": rule.name,
                "lang": "VRL",
                "product": {"name": "SecPlexus Ingest"}
            });
            if let Some(id) = rule.id {
                transformation["uid"] = json!(id);
            }
            if let Some(version) = rule.version {
                event["metadata"]["spx"]["parsing_rule_version"] = json!(version);
            }
            event["metadata"]["transformation_info_list"] = json!([transformation]);
        }
        let profiles: Vec<_> = class
            .profile_roots
            .iter()
            .filter(|(_, roots)| roots.iter().any(|root| present(value_at(&event, root))))
            .map(|(name, _)| name)
            .collect();
        if !profiles.is_empty() {
            event["metadata"]["profiles"] = json!(profiles);
        }
        Ok(event)
    }
}

fn http_activity(event: &Value, class: &Class) -> Option<i64> {
    let method = value_at(event, "http_request.http_method")?.as_str()?;
    class.http_method_activities.get(method).copied()
}

fn validate_event_fields(event: &Value, class: &Class) -> Result<(), EventError> {
    for field in &class.fields {
        if field.owner == "derived"
            || (field.owner == "platform" && field.path.starts_with("metadata"))
        {
            continue;
        }
        if let Some(value) = value_at(event, &field.path) {
            if !field.valid(value) {
                return Err(EventError::InvalidField(field.path.clone()));
            }
        } else if field.requirement == "required"
            && field
                .path
                .rsplit_once('.')
                .is_none_or(|(parent, _)| value_at(event, parent).is_some())
        {
            return Err(EventError::MissingField(field.path.clone()));
        }
    }
    validate_constraints(event, &class.constraints)?;
    for (code, label) in [
        ("activity_id", "activity_name"),
        ("severity_id", "severity"),
        ("status_id", "status"),
    ] {
        if event[code].as_i64() == Some(99) && !present(event.get(label)) {
            return Err(EventError::MissingField(label.into()));
        }
    }

    if !event["time"].as_i64().is_some_and(storable_millis) {
        return Err(EventError::InvalidField("time".into()));
    }
    Ok(())
}

impl Field {
    fn valid(&self, value: &Value) -> bool {
        if self.array {
            return value.as_array().is_some_and(|items| {
                items.len() <= 64 && items.iter().all(|item| self.valid_scalar(item))
            });
        }
        self.valid_scalar(value)
    }

    fn valid_scalar(&self, value: &Value) -> bool {
        match self.json_type.as_str() {
            "string" => value.as_str().is_some_and(|text| {
                (self.string_enum.is_empty()
                    || self.string_enum.iter().any(|allowed| allowed == text))
                    && (self.logical_type != "ip_t" || text.parse::<IpAddr>().is_ok())
            }),
            "integer" => value.as_i64().is_some_and(|integer| {
                (self.values.is_empty()
                    || self.values.iter().any(|allowed| allowed.value == integer))
                    && self
                        .integer_range
                        .as_ref()
                        .is_none_or(|bounds| (bounds.min..=bounds.max).contains(&integer))
                    && (self.logical_type != "port_t" || (0..=65535).contains(&integer))
                    && (self.path != "connection_info.protocol_num" || (0..=255).contains(&integer))
                    && (!self.path.starts_with("cumulative_traffic.") || integer >= 0)
            }),
            "number" => value.is_number(),
            "boolean" => value.is_boolean(),
            "object" => value.as_object().is_some_and(|object| {
                if self.members.is_empty() {
                    return true;
                }
                !object.is_empty()
                    && object.iter().all(|(key, value)| {
                        self.members
                            .get(key.as_str())
                            .is_some_and(|member| present(Some(value)) && member.valid(value))
                    })
                    && validate_constraints(value, &self.member_constraints).is_ok()
            }),
            _ => false,
        }
    }
}

fn value_at<'a>(value: &'a Value, path: &str) -> Option<&'a Value> {
    path.split('.')
        .try_fold(value, |parent, key| parent.get(key))
}

fn present(value: Option<&Value>) -> bool {
    match value {
        None | Some(Value::Null) => false,
        Some(Value::String(text)) => !text.trim().is_empty(),
        Some(Value::Array(items)) => !items.is_empty(),
        Some(Value::Object(fields)) => !fields.is_empty(),
        Some(_) => true,
    }
}

fn validate_constraints(event: &Value, constraints: &[Constraint]) -> Result<(), EventError> {
    for constraint in constraints {
        if constraint
            .when
            .as_ref()
            .is_some_and(|path| !present(value_at(event, path)))
        {
            continue;
        }
        let matching = constraint
            .paths
            .iter()
            .filter(|path| present(value_at(event, path)))
            .count();
        if matching == 0 {
            return Err(EventError::MissingField(constraint.paths.join("|")));
        }
        if matches!(constraint.mode, ConstraintMode::JustOne) && matching != 1 {
            return Err(EventError::InvalidField(constraint.paths.join("|")));
        }
    }
    Ok(())
}

/// ClickHouse DateTime64 的 UTC 毫秒存储边界，在线校验和归档共用。
pub(crate) fn storable_millis(value: i64) -> bool {
    (-2_208_988_800_000..10_413_792_000_000).contains(&value)
}
