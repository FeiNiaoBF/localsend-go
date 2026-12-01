package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

// BenchmarkSenderSendFile measures the local send path including file hashing,
// prepare-upload, HTTP upload, and progress events. The receiver discards the
// body so the result reflects sender/protocol overhead rather than disk speed.
func BenchmarkSenderSendFile(b *testing.B) {
	for _, size := range []int64{1 << 20, 16 << 20, 64 << 20} {
		b.Run(strconv.FormatInt(size>>20, 10)+"MiB", func(b *testing.B) {
			benchmarkSenderSendFile(b, size)
		})
	}
}

func benchmarkSenderSendFile(b *testing.B, size int64) {
	b.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			var request v2.PrepareUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			tokens := make(map[string]string, len(request.Files))
			for id := range request.Files {
				tokens[id] = "token-" + id
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v2.PrepareUploadResponse{SessionID: "bench", Files: tokens})
		case v2.UploadPath:
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		case v2.CancelPath:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	path := filepath.Join(b.TempDir(), "benchmark.bin")
	if err := os.WriteFile(path, bytes.Repeat([]byte{0x5a}, int(size)), 0o600); err != nil {
		b.Fatal(err)
	}

	sender := newBenchmarkSender(b)
	target := newBenchmarkTarget(b, server.URL)
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, err := sender.Send(context.Background(), target, []string{path}, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(result.Files) != 1 || !result.Files[0].Uploaded {
			b.Fatalf("unexpected result: %#v", result)
		}
	}
}

func newBenchmarkSender(b *testing.B) *Sender {
	b.Helper()
	identity, err := security.GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}
	info := v2.DeviceInfo{
		Alias:       "benchmark",
		Version:     v2.Version,
		DeviceType:  v2.DeviceHeadless,
		Fingerprint: identity.Fingerprint(),
		Port:        53317,
		Protocol:    v2.ProtocolHTTP,
	}
	sender, err := NewSender(identity, info, slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 1})))
	if err != nil {
		b.Fatal(err)
	}
	return sender
}

func newBenchmarkTarget(b *testing.B, rawURL string) Target {
	b.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		b.Fatal(err)
	}
	ip, err := netip.ParseAddr(parsed.Hostname())
	if err != nil {
		b.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		b.Fatal(err)
	}
	return Target{Addresses: []Address{{Protocol: v2.ProtocolHTTP, IP: ip, Port: uint16(port)}}}
}
