package schema

import "github.com/google/uuid"

// KafkaInputGroupPrefix 标识在外部 Kafka 集群建立的接入消费组。修改它会丢失已提交位点。
const KafkaInputGroupPrefix = "secplexus-ingest-"

// KafkaInputGroup 使用接入的永久 ID，使重启和配置更新继续使用同一组。
func KafkaInputGroup(id uuid.UUID) string { return KafkaInputGroupPrefix + id.String() }
