package v2

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// PrepareUploadPath negotiates a receive session and file tokens.
	PrepareUploadPath = "/api/localsend/v2/prepare-upload"

	// UploadPath carries one file body for a negotiated session.
	UploadPath = "/api/localsend/v2/upload"

	// CancelPath cancels a negotiated session.
	CancelPath = "/api/localsend/v2/cancel"
)

const (
	maxFileNameBytes = 255
	maxFileTypeBytes = 255
	maxPreviewBytes  = 1 << 20
	sha256HexLength  = 64
)

// FileMetadata describes one file offered by a sender.
type FileMetadata struct {
	ID       string               `json:"id"`
	FileName string               `json:"fileName"`
	Size     uint64               `json:"size"`
	FileType string               `json:"fileType,omitempty"`
	SHA256   string               `json:"sha256,omitempty"`
	Preview  string               `json:"preview,omitempty"`
	Metadata *FileMetadataDetails `json:"metadata,omitempty"`
}

// FileMetadataDetails carries optional timestamps. The receiver currently
// ignores them; they are accepted so official clients do not fail decoding.
type FileMetadataDetails struct {
	Modified string `json:"modified,omitempty"`
	Accessed string `json:"accessed,omitempty"`
}

// PrepareUploadRequest is the metadata-only body sent before file data.
type PrepareUploadRequest struct {
	Info  DeviceInfo              `json:"info"`
	Files map[string]FileMetadata `json:"files"`
}

// PrepareUploadResponse grants a session ID and one token per accepted file.
type PrepareUploadResponse struct {
	SessionID string            `json:"sessionId"`
	Files     map[string]string `json:"files"`
}

// Validate checks the sender info and every file entry. Limits on file count
// and total size belong to the receiver, not the wire format.
func (r PrepareUploadRequest) Validate() error {
	// The fingerprint is ignored over HTTPS because the certificate wins, so a
	// valid prepare request may omit it; the receiver falls back to the peer IP.
	if err := validateDeviceFields(r.Info.Alias, r.Info.Version, r.Info.DeviceModel, r.Info.DeviceType, r.Info.Fingerprint, false); err != nil {
		return fmt.Errorf("info: %w", err)
	}
	if r.Info.Port == 0 {
		return fmt.Errorf("info: port must not be zero")
	}
	if !r.Info.Protocol.Valid() {
		return fmt.Errorf("info: invalid protocol %q", r.Info.Protocol)
	}
	for fileID, file := range r.Files {
		if fileID == "" {
			return fmt.Errorf("file id must not be empty")
		}
		if file.ID != fileID {
			return fmt.Errorf("file %q: id %q does not match the map key", fileID, file.ID)
		}
		if err := file.Validate(); err != nil {
			return fmt.Errorf("file %q: %w", fileID, err)
		}
	}
	return nil
}

// Validate checks the session and token mapping returned by prepare-upload.
func (r PrepareUploadResponse) Validate() error {
	if r.SessionID == "" {
		return fmt.Errorf("sessionId must not be empty")
	}
	for fileID, token := range r.Files {
		if fileID == "" {
			return fmt.Errorf("file id must not be empty")
		}
		if token == "" {
			return fmt.Errorf("file %q: token must not be empty", fileID)
		}
	}
	return nil
}

// DecodePrepareUploadResponse parses and validates a prepare-upload response.
func DecodePrepareUploadResponse(data []byte) (PrepareUploadResponse, error) {
	var response PrepareUploadResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return PrepareUploadResponse{}, fmt.Errorf("decode prepare-upload response: %w", err)
	}
	if err := response.Validate(); err != nil {
		return PrepareUploadResponse{}, fmt.Errorf("validate prepare-upload response: %w", err)
	}
	return response, nil
}

// Validate checks one file's metadata. FileName must be a base name: receivers
// treat it as untrusted input and resolve it inside their own directory.
func (f FileMetadata) Validate() error {
	if f.FileName == "" {
		return fmt.Errorf("fileName must not be empty")
	}
	if len(f.FileName) > maxFileNameBytes || !utf8.ValidString(f.FileName) {
		return fmt.Errorf("fileName must be valid UTF-8 and at most %d bytes", maxFileNameBytes)
	}
	if containsControl(f.FileName) {
		return fmt.Errorf("fileName must not contain control characters")
	}
	if f.FileName == "." || f.FileName == ".." || strings.ContainsAny(f.FileName, `/\`) {
		return fmt.Errorf("fileName must be a base name without path separators")
	}
	if len(f.FileType) > maxFileTypeBytes || !utf8.ValidString(f.FileType) || containsControl(f.FileType) {
		return fmt.Errorf("fileType must be valid UTF-8, printable, and at most %d bytes", maxFileTypeBytes)
	}
	if len(f.Preview) > maxPreviewBytes {
		return fmt.Errorf("preview must be at most %d bytes", maxPreviewBytes)
	}
	if f.SHA256 != "" {
		if len(f.SHA256) != sha256HexLength {
			return fmt.Errorf("sha256 must be %d hex characters", sha256HexLength)
		}
		if _, err := hex.DecodeString(f.SHA256); err != nil {
			return fmt.Errorf("sha256 must be hex: %w", err)
		}
	}
	return nil
}

// DecodePrepareUpload parses and validates a prepare-upload request body.
func DecodePrepareUpload(data []byte) (PrepareUploadRequest, error) {
	var request PrepareUploadRequest
	if err := json.Unmarshal(data, &request); err != nil {
		return PrepareUploadRequest{}, fmt.Errorf("decode prepare-upload request: %w", err)
	}
	if err := request.Validate(); err != nil {
		return PrepareUploadRequest{}, fmt.Errorf("validate prepare-upload request: %w", err)
	}
	return request, nil
}
