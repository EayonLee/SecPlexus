package ingestion

import (
	"testing"

	"github.com/google/uuid"
)

func TestKafkaIdentitySurvivesReplayAndDistinguishesRecreatedTopics(t *testing.T) {
	inputID := uuid.MustParse("f4cfe036-5200-4d01-9927-16cb43cc9446")
	position := KafkaPosition{
		TopicID: uuid.MustParse("f9c3c021-85c2-46fe-b800-c4903805a1f6"), Partition: 2, Offset: 81,
	}
	source := position.SourceID(inputID)
	expected := uuid.NewSHA1(uuid.NameSpaceOID, []byte("spx-kafka-source/f4cfe036-5200-4d01-9927-16cb43cc9446/f9c3c021-85c2-46fe-b800-c4903805a1f6/2/81"))
	if source != expected {
		t.Fatalf("Kafka source ID = %v, want %v", source, expected)
	}
	original := source
	position.TopicID = uuid.New()
	if position.SourceID(inputID) == original {
		t.Fatal("recreated topic reused the prior record identity")
	}
}
