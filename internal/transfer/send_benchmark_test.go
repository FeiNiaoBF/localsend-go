package transfer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	v2 "localsend-go/internal/protocol/v2"
)

// BenchmarkSenderSendFile measures the local send path: hashing,
// prepare-upload, HTTP upload, and progress events. The receiver discards the
// body so the result reflects sender overhead rather than disk speed.
func BenchmarkSenderSendFile(b *testing.B) {
	const size = 8 << 20
	path := filepath.Join(b.TempDir(), "benchmark.bin")
	if err := os.WriteFile(path, bytes.Repeat([]byte{0x5a}, size), 0o600); err != nil {
		b.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2.InfoPath:
			w.WriteHeader(http.StatusOK)
		case v2.PrepareUploadPath:
			writePrepareResponse(b, w, "bench", allTokens(decodePrepareRequest(b, r)))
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

	sender := newTestSender(b)
	target := targetForServer(b, server.URL, v2.ProtocolHTTP, "")
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		result, err := sender.Send(context.Background(), target, []string{path}, nil)
		if err != nil {
			b.Fatal(err)
		}
		if len(result.Files) != 1 || !result.Files[0].Uploaded {
			b.Fatalf("result = %#v", result)
		}
	}
}
