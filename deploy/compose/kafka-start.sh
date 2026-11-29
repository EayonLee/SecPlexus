#!/bin/sh
set -eu
umask 077

: "${SPX_KAFKA_USERNAME:?Set the Kafka username}"
: "${SPX_KAFKA_PASSWORD:?Set the Kafka password}"

# KafkaServer 与容器内的 KafkaClient 使用同一账号。引号和反斜杠按 JAAS 语法转义。
escape_jaas() { printf '%s' "$1" | sed 's/[\\"]/\\&/g'; }
user=$(escape_jaas "$SPX_KAFKA_USERNAME")
password=$(escape_jaas "$SPX_KAFKA_PASSWORD")
{
  printf 'KafkaServer { org.apache.kafka.common.security.plain.PlainLoginModule required username="%s" password="%s" "user_%s"="%s"; };\n' "$user" "$password" "$user" "$password"
  printf 'KafkaClient { org.apache.kafka.common.security.plain.PlainLoginModule required username="%s" password="%s"; };\n' "$user" "$password"
} > /tmp/secplexus-kafka-jaas.conf
printf '%s\n' 'security.protocol=SASL_PLAINTEXT' 'sasl.mechanism=PLAIN' > /tmp/secplexus-kafka-client.properties
exec /etc/kafka/docker/run
