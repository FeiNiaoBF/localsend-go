package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"localsend-go/internal/app"
)

type fakeAsker struct {
	mu       sync.Mutex
	sessions []app.ReceiveSession
	closed   map[string]bool
	events   chan app.ReceiveEvent
	accepted chan string
	rejected chan string
}

func newFakeAsker() *fakeAsker {
	return &fakeAsker{
		closed:   make(map[string]bool),
		events:   make(chan app.ReceiveEvent, 4),
		accepted: make(chan string, 4),
		rejected: make(chan string, 4),
	}
}

func (f *fakeAsker) ReceiveEvents() <-chan app.ReceiveEvent { return f.events }

func (f *fakeAsker) Sessions() []app.ReceiveSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := make([]app.ReceiveSession, 0, len(f.sessions))
	for _, session := range f.sessions {
		if !f.closed[session.ID] {
			result = append(result, session)
		}
	}
	return result
}

func (f *fakeAsker) AcceptTransfer(id string) error {
	f.mu.Lock()
	f.closed[id] = true
	f.mu.Unlock()
	f.accepted <- id
	return nil
}

func (f *fakeAsker) RejectTransfer(id string) error {
	f.mu.Lock()
	f.closed[id] = true
	f.mu.Unlock()
	f.rejected <- id
	return nil
}

func TestAskPromptDecisions(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "yes", input: "y\n", want: "accepted"},
		{name: "full yes", input: "yes\n", want: "accepted"},
		{name: "no", input: "n\n", want: "rejected"},
		{name: "full no", input: "no\n", want: "rejected"},
		{name: "empty answer", input: "\n", want: "rejected"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			receiver := newFakeAsker()
			receiver.sessions = []app.ReceiveSession{{
				ID:          "session-1",
				SenderAlias: "sender",
				State:       app.ReceiveOffered,
				Files:       []app.ReceiveFile{{ID: "file", Name: "hello.txt", Size: 12}},
			}}
			writer, output := startPrompt(t, receiver)
			receiver.events <- app.ReceiveEvent{State: app.ReceiveOffered, SessionID: "session-1", SenderAlias: "sender"}
			waitOutput(t, output, "Accept? [y/N]:")
			if !strings.Contains(output.String(), "hello.txt") {
				t.Errorf("prompt did not list the file: %q", output.String())
			}
			if _, err := writer.Write([]byte(test.input)); err != nil {
				t.Fatal(err)
			}
			select {
			case id := <-receiver.accepted:
				if test.want != "accepted" || id != "session-1" {
					t.Fatalf("accepted %q, want accept session-1", id)
				}
			case id := <-receiver.rejected:
				if test.want != "rejected" || id != "session-1" {
					t.Fatalf("rejected %q, want reject session-1", id)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("prompt did not reach a decision; output: %q", output.String())
			}
		})
	}
}

func TestAskPromptRetriesInvalidInput(t *testing.T) {
	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{ID: "session-1", State: app.ReceiveOffered}}
	writer, output := startPrompt(t, receiver)
	receiver.events <- app.ReceiveEvent{State: app.ReceiveOffered, SessionID: "session-1"}
	waitOutput(t, output, "Accept? [y/N]:")
	if _, err := writer.Write([]byte("maybe\n")); err != nil {
		t.Fatal(err)
	}
	waitOutput(t, output, "Please answer y or n.")
	if _, err := writer.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-receiver.accepted:
		if id != "session-1" {
			t.Fatalf("accepted %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not accept after a retry")
	}
}

func TestAskPromptRejectsOnEOF(t *testing.T) {
	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{ID: "session-eof", State: app.ReceiveOffered}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runAskPrompt(ctx, receiver, strings.NewReader(""), io.Discard)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("prompt did not stop")
		}
	})
	receiver.events <- app.ReceiveEvent{State: app.ReceiveOffered, SessionID: "session-eof"}
	select {
	case id := <-receiver.rejected:
		if id != "session-eof" {
			t.Fatalf("rejected %q, want session-eof", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not reject after EOF")
	}
}

func TestAskPromptRecoversDroppedOffer(t *testing.T) {
	previous := askReconcileInterval
	askReconcileInterval = 20 * time.Millisecond
	defer func() { askReconcileInterval = previous }()

	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{ID: "dropped", State: app.ReceiveOffered, SenderAlias: "sender"}}
	writer, output := startPrompt(t, receiver)
	waitOutput(t, output, "Accept? [y/N]:")
	if _, err := writer.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-receiver.accepted:
		if id != "dropped" {
			t.Fatalf("accepted %q, want dropped", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not recover the dropped offer")
	}
}

func TestValidateReceiveFlags(t *testing.T) {
	tests := []struct {
		name   string
		dir    string
		accept bool
		ask    bool
		json   bool
		want   string
	}{
		{name: "default deny"},
		{name: "accept without dir", accept: true, want: "-accept requires -receive-dir"},
		{name: "ask without dir", ask: true, want: "-ask requires -receive-dir"},
		{name: "ask and accept", dir: "dir", accept: true, ask: true, want: "-ask and -accept are mutually exclusive"},
		{name: "ask and json", dir: "dir", ask: true, json: true, want: "-ask and -json are mutually exclusive"},
		{name: "ask", dir: "dir", ask: true},
		{name: "accept", dir: "dir", accept: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateReceiveFlags(test.dir, test.accept, test.ask, test.json)
			if test.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != test.want {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestParseMulticastAddress(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantIP  string
		wantErr bool
	}{
		{name: "default", value: "224.0.0.167:53317", wantIP: "224.0.0.167"},
		{name: "custom", value: "239.255.42.99:1234", wantIP: "239.255.42.99"},
		{name: "not an address", value: "not-an-address", wantErr: true},
		{name: "unicast address", value: "192.168.1.2:53317", wantErr: true},
		{name: "IPv6 address", value: "[ff02::1]:53317", wantErr: true},
		{name: "zero port", value: "224.0.0.167:0", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ip, _, err := parseMulticastAddress(test.value)
			if test.wantErr {
				if err == nil {
					t.Fatalf("parseMulticastAddress(%q) succeeded", test.value)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ip.String() != test.wantIP {
				t.Errorf("IP = %s, want %s", ip, test.wantIP)
			}
		})
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func startPrompt(t *testing.T, receiver receiveAsker) (io.Writer, *syncBuffer) {
	t.Helper()
	reader, writer := io.Pipe()
	output := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runAskPrompt(ctx, receiver, reader, output)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		_ = writer.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("prompt did not stop")
		}
	})
	return writer, output
}

func waitOutput(t *testing.T, output *syncBuffer, fragment string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if strings.Contains(output.String(), fragment) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("output %q did not contain %q", output.String(), fragment)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
