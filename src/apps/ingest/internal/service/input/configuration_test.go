package input

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
)

func TestDeviceCredentialAndSourceContracts(t *testing.T) {
	cfg, token, err := (Settings{Protocol: enum.InputHTTP}).prepare()
	digest := sha256.Sum256([]byte(token))
	if err != nil || token == "" || cfg.TokenDigest != hex.EncodeToString(digest[:]) {
		t.Fatalf("HTTP credential was not issued correctly")
	}
	for _, s := range []Settings{{Protocol: enum.InputSyslog}, {Protocol: enum.InputKafka, Topic: "..", Brokers: []string{"localhost:9092"}}, {Protocol: enum.InputKafka, Topic: "events", Brokers: []string{"host:0"}}, {Protocol: enum.InputKafka, Topic: "events", Brokers: []string{"host:9092"}, Credential: "9bad"}} {
		if _, _, err := s.prepare(); err == nil {
			t.Errorf("accepted invalid %s settings", s.Protocol)
		}
	}
	cfg, _, err = (Settings{Protocol: enum.InputKafka, Topic: "events", Brokers: []string{"[::1]:9092"}}).prepare()
	if err != nil || cfg.StartPosition != "since_created" {
		t.Fatal(cfg, err)
	}
}
