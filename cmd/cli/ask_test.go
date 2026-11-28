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
	mu            sync.Mutex
	acceptedValue bool
	events        chan app.ReceiveEvent
	sessions      []app.ReceiveSession
	accepted      chan string
	rejected      chan string
}

func newFakeAsker() *fakeAsker {
	return &fakeAsker{
		events:   make(chan app.ReceiveEvent, 4),
		accepted: make(chan string, 4),
		rejected: make(chan string, 4),
	}
}

func (f *fakeAsker) ReceiveEvents() <-chan app.ReceiveEvent { return f.events }
func (f *fakeAsker) Sessions() []app.ReceiveSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.acceptedValue {
		return nil
	}
	return f.sessions
}
func (f *fakeAsker) AcceptTransfer(id string) error {
	f.mu.Lock()
	f.acceptedValue = true
	f.mu.Unlock()
	f.accepted <- id
	return nil
}
func (f *fakeAsker) RejectTransfer(id string) error {
	f.rejected <- id
	return nil
}

func TestAskPromptAcceptsOffer(t *testing.T) {
	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{
		ID:          "session-1",
		SenderAlias: "sender",
		State:       app.ReceiveOffered,
		Files:       []app.ReceiveFile{{ID: "file", Name: "hello.txt", Size: 12}},
	}}
	reader, writer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runAskPrompt(ctx, receiver, reader, &bytes.Buffer{})
		close(done)
	}()
	receiver.events <- app.ReceiveEvent{State: app.ReceiveOffered, SessionID: "session-1", SenderAlias: "sender"}
	if _, err := writer.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-receiver.accepted:
		if id != "session-1" {
			t.Fatalf("accepted %q, want session-1", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not accept the offer")
	}
	cancel()
	_ = writer.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not stop")
	}
}

func TestAskPromptRejectsOnNo(t *testing.T) {
	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{ID: "session-2", State: app.ReceiveOffered}}
	reader, writer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runAskPrompt(ctx, receiver, reader, &bytes.Buffer{})
		close(done)
	}()
	receiver.events <- app.ReceiveEvent{State: app.ReceiveOffered, SessionID: "session-2"}
	if _, err := writer.Write([]byte("n\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-receiver.rejected:
		if id != "session-2" {
			t.Fatalf("rejected %q, want session-2", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not reject the offer")
	}
	cancel()
	_ = writer.Close()
	<-done
}

func TestAskPromptRejectsWhenInputCloses(t *testing.T) {
	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{ID: "session-3", State: app.ReceiveOffered}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runAskPrompt(ctx, receiver, strings.NewReader(""), &bytes.Buffer{})
		close(done)
	}()
	receiver.events <- app.ReceiveEvent{State: app.ReceiveOffered, SessionID: "session-3"}
	select {
	case id := <-receiver.rejected:
		if id != "session-3" {
			t.Fatalf("rejected %q, want session-3", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not reject after EOF")
	}
	cancel()
	<-done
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

func TestAskPromptRecoversDroppedOffer(t *testing.T) {
	oldInterval := askReconcileInterval
	askReconcileInterval = 20 * time.Millisecond
	defer func() { askReconcileInterval = oldInterval }()

	receiver := newFakeAsker()
	receiver.sessions = []app.ReceiveSession{{ID: "dropped", State: app.ReceiveOffered, SenderAlias: "sender"}}
	reader, writer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runAskPrompt(ctx, receiver, reader, &bytes.Buffer{})
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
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
	cancel()
	_ = writer.Close()
	<-done
}
