// Command kafka-send 向浏览器用例自有的入站主题发送一条日志。
package main

import (
	"context"
	"flag"
	"log"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

func main() {
	brokers := flag.String("brokers", "", "bootstrap servers")
	topic := flag.String("topic", "", "test input topic")
	message := flag.String("message", `{"message":"input acceptance"}`, "test record value")
	timestamp := flag.String("timestamp", "", "record timestamp in RFC3339 format")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(*brokers, ",")...), kgo.AllowAutoTopicCreation())
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()
	record := &kgo.Record{Topic: *topic, Value: []byte(*message)}
	if *timestamp != "" {
		record.Timestamp, err = time.Parse(time.RFC3339Nano, *timestamp)
		if err != nil {
			log.Fatal(err)
		}
	}
	if err := client.ProduceSync(ctx, record).FirstErr(); err != nil {
		log.Fatal(err)
	}
}
