package v2

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodePrepareUpload(t *testing.T) {
	request := PrepareUploadRequest{
		Info: testSenderInfo(),
		Files: map[string]FileMetadata{
			"file-a": {
				ID:       "file-a",
				FileName: "photo.png",
				Size:     42,
				FileType: "image/png",
				SHA256:   strings.Repeat("a", 64),
				Metadata: &FileMetadataDetails{Modified: "2026-01-01T12:00:00Z"},
			},
			"file-b": {
				ID:       "file-b",
				FileName: "notes.txt",
				Size:     0,
			},
		},
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := DecodePrepareUpload(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded.Files) != 2 {
		t.Fatalf("files = %d, want 2", len(decoded.Files))
	}
	file := decoded.Files["file-a"]
	if file.FileName != "photo.png" || file.Size != 42 || file.FileType != "image/png" {
		t.Errorf("decoded file = %#v", file)
	}
	if decoded.Info.Fingerprint != "sender" {
		t.Errorf("fingerprint = %q, want sender", decoded.Info.Fingerprint)
	}
}

func TestDecodePrepareUploadRejectsInvalidFiles(t *testing.T) {
	validSHA := strings.Repeat("0", 64)
	tests := []struct {
		name string
		file FileMetadata
		key  string
	}{
		{name: "missing name", file: FileMetadata{ID: "file", Size: 1}, key: "file"},
		{name: "path separator", file: FileMetadata{ID: "file", FileName: "../evil", Size: 1}, key: "file"},
		{name: "backslash", file: FileMetadata{ID: "file", FileName: `dir\evil`, Size: 1}, key: "file"},
		{name: "dot", file: FileMetadata{ID: "file", FileName: ".", Size: 1}, key: "file"},
		{name: "id mismatch", file: FileMetadata{ID: "other", FileName: "a.txt", Size: 1}, key: "file"},
		{name: "short checksum", file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, SHA256: "abc"}, key: "file"},
		{name: "non-hex checksum", file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, SHA256: strings.Repeat("z", 64)}, key: "file"},
		{name: "control in name", file: FileMetadata{ID: "file", FileName: "a\x00b", Size: 1}, key: "file"},
		{name: "valid", file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, SHA256: validSHA}, key: "file"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := PrepareUploadRequest{
				Info:  testSenderInfo(),
				Files: map[string]FileMetadata{test.key: test.file},
			}
			encoded, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			_, err = DecodePrepareUpload(encoded)
			if test.name == "valid" {
				if err != nil {
					t.Fatalf("DecodePrepareUpload() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("DecodePrepareUpload() accepted invalid file metadata")
			}
		})
	}
}

func TestPrepareUploadAllowsMissingFingerprint(t *testing.T) {
	info := testSenderInfo()
	info.Fingerprint = ""
	request := PrepareUploadRequest{Info: info, Files: map[string]FileMetadata{}}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePrepareUpload(encoded); err != nil {
		t.Fatalf("DecodePrepareUpload() rejected an HTTPS-style request without a fingerprint: %v", err)
	}
}

func TestDecodePrepareUploadAllowsEmptyFileMap(t *testing.T) {
	request := PrepareUploadRequest{Info: testSenderInfo(), Files: map[string]FileMetadata{}}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePrepareUpload(encoded); err != nil {
		t.Fatalf("DecodePrepareUpload() error = %v", err)
	}
}

func TestDecodePrepareUploadResponse(t *testing.T) {
	response := PrepareUploadResponse{
		SessionID: "session",
		Files:     map[string]string{"file-a": "token-a"},
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodePrepareUploadResponse(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.SessionID != "session" || decoded.Files["file-a"] != "token-a" {
		t.Errorf("decoded response = %#v", decoded)
	}
}

func TestDecodePrepareUploadResponseRejectsInvalidTokens(t *testing.T) {
	tests := []string{
		`{"sessionId":""}`,
		`{"sessionId":"session","files":{"file":""}}`,
		`{"sessionId":"session","files":{"":"token"}}`,
	}
	for _, input := range tests {
		if _, err := DecodePrepareUploadResponse([]byte(input)); err == nil {
			t.Errorf("DecodePrepareUploadResponse(%s) succeeded, want error", input)
		}
	}
}

func testSenderInfo() DeviceInfo {
	return DeviceInfo{
		Alias:       "sender",
		Version:     Version,
		DeviceType:  DeviceHeadless,
		Fingerprint: "sender",
		Port:        53317,
		Protocol:    ProtocolHTTP,
	}
}
