package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"localsend-go/internal/app"
	v2 "localsend-go/internal/protocol/v2"
)

func TestAskPromptWithAppHTTP(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	receiveDir := t.TempDir()
	application, err := app.New(app.Config{
		Alias:           "cli-ask-test",
		DeviceType:      v2.DeviceHeadless,
		Protocol:        v2.ProtocolHTTP,
		Port:            0,
		MulticastGroup:  netip.MustParseAddr("239.255.42.99"),
		MulticastPort:   freeCLIUDPPort(t),
		IdentityDir:     t.TempDir(),
		ReceiveDir:      receiveDir,
		ReceiveApproval: app.ReceiveApprovalAsk,
		OfferTimeout:    time.Second,
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopApp := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- application.Run(runCtx) }()
	t.Cleanup(func() {
		stopApp()
		select {
		case err := <-runErr:
			if err != nil {
				t.Errorf("app stopped: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("app did not stop")
		}
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", application.Port())
	waitCLIHTTP(t, base+v2.InfoPath)

	inputReader, inputWriter := io.Pipe()
	promptCtx, stopPrompt := context.WithCancel(context.Background())
	output := &cliSyncBuffer{}
	promptDone := make(chan struct{})
	go func() {
		runAskPrompt(promptCtx, application, inputReader, output)
		close(promptDone)
	}()
	t.Cleanup(func() {
		stopPrompt()
		_ = inputWriter.Close()
		select {
		case <-promptDone:
		case <-time.After(2 * time.Second):
			t.Error("prompt did not stop")
		}
	})

	content := []byte("accepted through CLI prompt")
	payload, err := json.Marshal(v2.PrepareUploadRequest{
		Info: v2.DeviceInfo{
			Alias:       "sender",
			Version:     v2.Version,
			DeviceType:  v2.DeviceHeadless,
			Fingerprint: "sender-fingerprint",
			Port:        53317,
			Protocol:    v2.ProtocolHTTP,
		},
		Files: map[string]v2.FileMetadata{
			"file": {ID: "file", FileName: "cli-ask.txt", Size: uint64(len(content))},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	preparedResult := make(chan cliPrepareResult, 1)
	go func() {
		response, err := http.Post(base+v2.PrepareUploadPath, "application/json", bytes.NewReader(payload))
		preparedResult <- cliPrepareResult{response: response, err: err}
	}()

	if !waitForCLIPrompt(output, "Accept?") {
		t.Fatalf("CLI prompt did not appear; output=%q", output.String())
	}
	if _, err := inputWriter.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	var prepared v2.PrepareUploadResponse
	select {
	case result := <-preparedResult:
		if result.err != nil {
			t.Fatal(result.err)
		}
		defer result.response.Body.Close()
		if result.response.StatusCode != http.StatusOK {
			t.Fatalf("prepare status = %d", result.response.StatusCode)
		}
		if err := json.NewDecoder(result.response.Body).Decode(&prepared); err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("prepare-upload did not return after CLI accept")
	}
	if prepared.Files["file"] == "" {
		t.Fatalf("prepare response has no token: %#v", prepared)
	}

	query := url.Values{}
	query.Set("sessionId", prepared.SessionID)
	query.Set("fileId", "file")
	query.Set("token", prepared.Files["file"])
	upload, err := http.Post(base+v2.UploadPath+"?"+query.Encode(), "application/octet-stream", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer upload.Body.Close()
	if upload.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", upload.StatusCode)
	}
	got, err := os.ReadFile(filepath.Join(receiveDir, "cli-ask.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("content = %q, want %q", got, content)
	}
	if !strings.Contains(output.String(), "Accepted") {
		t.Fatalf("CLI output has no accepted confirmation: %q", output.String())
	}
}

type cliPrepareResult struct {
	response *http.Response
	err      error
}

type cliSyncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *cliSyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *cliSyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func freeCLIUDPPort(t *testing.T) uint16 {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	return uint16(port)
}

func waitCLIHTTP(t *testing.T, target string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err := http.Get(target)
		if err == nil {
			_ = response.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("HTTP did not become ready: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitForCLIPrompt(output *cliSyncBuffer, fragment string) bool {
	deadline := time.Now().Add(3 * time.Second)
	for {
		if strings.Contains(output.String(), fragment) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
