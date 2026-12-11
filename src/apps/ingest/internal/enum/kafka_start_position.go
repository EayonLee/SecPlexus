package enum

// KafkaStartPosition 决定源消费组尚无已提交位点时，从哪里开始读取。
type KafkaStartPosition string

const (
	// KafkaSinceCreated 从接入创建时间开始读取；设备此前发送的消息不纳入接入。
	KafkaSinceCreated KafkaStartPosition = "since_created"
	// KafkaEarliest 从分区仍保留的最早消息开始读取。
	KafkaEarliest KafkaStartPosition = "earliest"
)
