package handler

import (
	"bytes"
	"testing"
)

func TestRequestFramingPreservesJSONAndRecordBytes(t *testing.T) {
	body := []byte(" [1,2]\r\n")
	records, tooMany := frameRequest(body, false)
	if tooMany || len(records) != 1 || !bytes.Equal(records[0], body) {
		t.Fatalf("JSON framing = %q, overflow %v", records, tooMany)
	}
	records, tooMany = frameRequest([]byte(" a \r\n\t\r\n\xff \n"), true)
	if tooMany || len(records) != 2 || string(records[0]) != " a " || string(records[1]) != "\xff " {
		t.Fatalf("line framing = %q, overflow %v", records, tooMany)
	}
	if _, tooMany = frameRequest(bytes.Repeat([]byte("line\n"), 1001), true); !tooMany {
		t.Fatal("1001 records must exceed the batch limit")
	}
}
