package v2

import (
	"encoding/json"
	"strings"
	"testing"
)

const validPrepareJSON = `{
	"info": {
		"alias": "sender",
		"version": "2.2",
		"deviceType": "headless",
		"fingerprint": "sender",
		"port": 53317,
		"protocol": "http"
	},
	"files": {
		"file-a": {
			"id": "file-a",
			"fileName": "photo.png",
			"size": 42,
			"fileType": "image/png",
			"sha256": "` + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `",
			"metadata": {"modified": "2026-01-01T12:00:00Z"}
		},
		"file-b": {
			"id": "file-b",
			"fileName": "notes.txt",
			"size": 0
		}
	}
}`

func TestDecodePrepareUpload(t *testing.T) {
	request, err := DecodePrepareUpload([]byte(validPrepareJSON))
	if err != nil {
		t.Fatal(err)
	}
	if request.Info.Fingerprint != "sender" || request.Info.Port != 53317 {
		t.Errorf("info = %#v", request.Info)
	}
	if len(request.Files) != 2 {
		t.Fatalf("files = %d, want 2", len(request.Files))
	}
	file := request.Files["file-a"]
	if file.FileName != "photo.png" || file.Size != 42 || file.FileType != "image/png" {
		t.Errorf("file-a = %#v", file)
	}
	if file.Metadata == nil || file.Metadata.Modified != "2026-01-01T12:00:00Z" {
		t.Errorf("metadata = %#v, want modified timestamp", file.Metadata)
	}
	if empty := request.Files["file-b"]; empty.FileName != "notes.txt" || empty.Size != 0 {
		t.Errorf("file-b = %#v", empty)
	}
}

func TestDecodePrepareUploadRejectsInvalidFiles(t *testing.T) {
	sha := strings.Repeat("a", 64)
	tests := []struct {
		name string
		info DeviceInfo
		key  string
		file FileMetadata
	}{
		{
			name: "valid",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, SHA256: sha},
		},
		{
			name: "missing name",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", Size: 1},
		},
		{
			name: "forward slash",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "dir/evil", Size: 1},
		},
		{
			name: "backslash",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: `dir\evil`, Size: 1},
		},
		{
			name: "dot",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: ".", Size: 1},
		},
		{
			name: "dot dot",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "..", Size: 1},
		},
		{
			name: "control in name",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a\x00b", Size: 1},
		},
		{
			name: "id mismatch",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "other", FileName: "a.txt", Size: 1},
		},
		{
			name: "short checksum",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, SHA256: "abc"},
		},
		{
			name: "non-hex checksum",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, SHA256: strings.Repeat("z", 64)},
		},
		{
			name: "control in file type",
			info: testSenderInfo(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1, FileType: "a\x00b"},
		},
		{
			name: "empty file id",
			info: testSenderInfo(),
			key:  "",
			file: FileMetadata{ID: "", FileName: "a.txt", Size: 1},
		},
		{
			name: "zero port",
			info: func() DeviceInfo { info := testSenderInfo(); info.Port = 0; return info }(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1},
		},
		{
			name: "invalid info protocol",
			info: func() DeviceInfo { info := testSenderInfo(); info.Protocol = "ftp"; return info }(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1},
		},
		{
			name: "empty info alias",
			info: func() DeviceInfo { info := testSenderInfo(); info.Alias = ""; return info }(),
			key:  "file",
			file: FileMetadata{ID: "file", FileName: "a.txt", Size: 1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(PrepareUploadRequest{
				Info:  test.info,
				Files: map[string]FileMetadata{test.key: test.file},
			})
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
				t.Fatal("DecodePrepareUpload accepted invalid metadata")
			}
		})
	}
}

func TestDecodePrepareUploadAllowsEmptyFileMapAndMissingFingerprint(t *testing.T) {
	info := testSenderInfo()
	info.Fingerprint = ""
	encoded, err := json.Marshal(PrepareUploadRequest{Info: info, Files: map[string]FileMetadata{}})
	if err != nil {
		t.Fatal(err)
	}
	request, err := DecodePrepareUpload(encoded)
	if err != nil {
		t.Fatalf("DecodePrepareUpload() rejected an HTTPS-style empty request: %v", err)
	}
	if len(request.Files) != 0 {
		t.Fatalf("files = %d, want 0", len(request.Files))
	}
}

func TestDecodePrepareUploadResponse(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid", input: `{"sessionId":"session","files":{"file-a":"token-a"}}`},
		{name: "empty session", input: `{"sessionId":""}`, wantErr: true},
		{name: "empty token", input: `{"sessionId":"session","files":{"file":""}}`, wantErr: true},
		{name: "empty file id", input: `{"sessionId":"session","files":{"":"token"}}`, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, err := DecodePrepareUploadResponse([]byte(test.input))
			if test.wantErr {
				if err == nil {
					t.Fatalf("DecodePrepareUploadResponse accepted invalid input: %#v", response)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if response.SessionID != "session" || response.Files["file-a"] != "token-a" {
				t.Errorf("response = %#v", response)
			}
		})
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
