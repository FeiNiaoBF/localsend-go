package main

import (
	"encoding/json"
	"io"
	"os"
	"testing"

	"localsend-go/internal/app"
)

func TestPrintEventJSONRemoved(t *testing.T) {
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	printEvent(app.Event{Device: app.Device{Fingerprint: "peer-fingerprint"}, Removed: true}, true)
	_ = writer.Close()
	os.Stdout = original
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Event  string     `json:"event"`
		Device app.Device `json:"device"`
	}
	if err := json.Unmarshal(data, &output); err != nil {
		t.Fatalf("invalid JSON %q: %v", data, err)
	}
	if output.Event != "removed" || output.Device.Fingerprint != "peer-fingerprint" {
		t.Fatalf("unexpected output: %#v", output)
	}
}
