package event

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestExportPreservesIntegerAndOmitsInternalContext(t *testing.T) {
	c, e := LoadCatalog()
	if e != nil {
		t.Fatal(e)
	}
	out, e := c.Export(json.RawMessage(`{"class_uid":4002,"time":9007199254740993,"metadata":{"uid":"event","spx":{"input_id":"private"}},"private":"hidden"}`))
	if e != nil || bytes.Contains(out, []byte("private")) || bytes.Contains(out, []byte("spx")) || !bytes.Contains(out, []byte("9007199254740993")) {
		t.Fatalf("export %s, %v", out, e)
	}
}
