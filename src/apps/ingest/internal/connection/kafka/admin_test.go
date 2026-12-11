package kafka

import (
	"testing"

	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestCheckTopicSettings(t *testing.T) {
	expected := map[string]int64{"events": 604800000, "raw": 86400000}
	for _, test := range []struct {
		retention, limit string
		valid            bool
	}{{"86400000", "1048576", true}, {"604800000", "1048576", false}, {"86400000", "1024", false}, {"86400000", "broken", false}} {
		event := "604800000"
		response := []kmsg.DescribeConfigsResponseResource{
			{ResourceName: "events", ResourceType: kmsg.ConfigResourceTypeTopic, Configs: []kmsg.DescribeConfigsResponseResourceConfig{{Name: "retention.ms", Value: &event}}},
			{ResourceName: "raw", ResourceType: kmsg.ConfigResourceTypeTopic, Configs: []kmsg.DescribeConfigsResponseResourceConfig{{Name: "retention.ms", Value: &test.retention}, {Name: "max.message.bytes", Value: &test.limit}}}}
		err := checkTopicSettings(response, expected, "raw")
		if (err == nil) != test.valid {
			t.Fatalf("got %v for %+v", err, test)
		}
		if checkTopicSettings(response[:1], expected, "raw") == nil {
			t.Fatal("accepted missing topic")
		}
	}
}
