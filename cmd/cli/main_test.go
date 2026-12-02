package main

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"localsend-go/internal/app"
)

func TestPrintEventJSON(t *testing.T) {
	output := captureStdout(t, func() {
		printEvent(app.Event{Device: app.Device{Fingerprint: "peer-fingerprint"}, Removed: true}, true)
	})
	var decoded struct {
		Event  string     `json:"event"`
		Device app.Device `json:"device"`
	}
	if err := json.Unmarshal(output, &decoded); err != nil {
		t.Fatalf("invalid JSON %q: %v", output, err)
	}
	if decoded.Event != "removed" || decoded.Device.Fingerprint != "peer-fingerprint" {
		t.Fatalf("output = %#v", decoded)
	}
}

func TestPrintEventText(t *testing.T) {
	output := captureStdout(t, func() {
		printEvent(app.Event{
			Device: app.Device{
				Alias:       "peer",
				Version:     "2.2",
				Fingerprint: "peer-fingerprint",
				Confirmed:   true,
			},
		}, false)
	})
	for _, fragment := range []string{`updated`, `alias="peer"`, `fingerprint=peer-fingerprint`, `confirmed=true`} {
		if !strings.Contains(string(output), fragment) {
			t.Errorf("output %q is missing %q", output, fragment)
		}
	}
}

func captureStdout(t *testing.T, action func()) []byte {
	t.Helper()
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	action()
	_ = writer.Close()
	os.Stdout = original
	t.Cleanup(func() { _ = reader.Close() })
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
