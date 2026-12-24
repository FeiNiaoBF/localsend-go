package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	v2 "localsend-go/internal/protocol/v2"
	"localsend-go/internal/security"
)

const (
	sendPreflightTimeout      = 3 * time.Second
	sendPrepareTimeout        = 40 * time.Second
	sendResponseHeaderTimeout = 45 * time.Second
	sendCancelTimeout         = 2 * time.Second
	sendProgressInterval      = 250 * time.Millisecond
	maxSendResponseBody       = 64 << 10
	sendHashBufferSize        = 128 << 10
)

// sendHashBufferPool reuses the hash buffer across sends; each send still
// hashes its file independently. Storing a *[]byte avoids the per-Put slice
// copy that pooling a bare slice would cause (staticcheck SA6002).
var sendHashBufferPool = sync.Pool{
	New: func() any {
		buf := make([]byte, sendHashBufferSize)
		return &buf
	},
}

// Address is one endpoint offered by a send target.
type Address struct {
	Protocol v2.Protocol
	IP       netip.Addr
	Port     uint16
}

func (a Address) String() string {
	return string(a.Protocol) + "://" + net.JoinHostPort(a.IP.String(), strconv.Itoa(int(a.Port)))
}

func (a Address) baseURL() string {
	return a.String()
}

func (a Address) valid() bool {
	return a.Protocol.Valid() && a.IP.IsValid() && a.Port != 0
}

// Target is a peer selected for sending; HTTPS requires a pinned fingerprint.
type Target struct {
	Fingerprint string
	Addresses   []Address
}

// Validate checks a resolved target before any network operation.
func (t Target) Validate() error {
	if len(t.Addresses) == 0 {
		return fmt.Errorf("target has no address")
	}
	hasHTTPS := false
	for _, address := range t.Addresses {
		if !address.valid() {
			return fmt.Errorf("invalid target address %s", address)
		}
		if address.Protocol == v2.ProtocolHTTPS {
			hasHTTPS = true
		}
	}
	if hasHTTPS && strings.TrimSpace(t.Fingerprint) == "" {
		return fmt.Errorf("HTTPS target requires a pinned fingerprint")
	}
	if !hasHTTPS && strings.TrimSpace(t.Fingerprint) != "" {
		return fmt.Errorf("fingerprint is only valid for an HTTPS target")
	}
	return nil
}

// SendState is the lifecycle state reported by Sender.
type SendState string

const (
	SendPreparing SendState = "preparing"
	SendUploading SendState = "uploading"
	SendFileDone  SendState = "file-done"
	SendCompleted SendState = "completed"
	SendCancelled SendState = "cancelled"
	SendFailed    SendState = "failed"
)

// SendEvent is delivered synchronously on the goroutine that called Send.
type SendEvent struct {
	State    SendState
	FileID   string
	FileName string
	Bytes    int64
	Total    int64
	Address  string
	Err      error
}

// FileResult records the outcome of one file.
type FileResult struct {
	ID       string
	FileName string
	Size     uint64
	Bytes    int64
	Uploaded bool
	Err      error
}

// SendResult records per-file outcomes; completed files stay committed on failure.
type SendResult struct {
	SessionID string
	Address   Address
	Files     []FileResult
}

// StatusError maps a non-success HTTP response from the receiver.
type StatusError struct {
	Operation  string
	StatusCode int
	FileName   string
	Body       string
}

func (e *StatusError) Error() string {
	prefix := e.Operation
	if e.FileName != "" {
		prefix = fmt.Sprintf("%s (%s)", prefix, e.FileName)
	}
	message := strings.TrimSpace(e.Body)
	if message == "" {
		return fmt.Sprintf("%s: HTTP %d", prefix, e.StatusCode)
	}
	return fmt.Sprintf("%s: HTTP %d: %s", prefix, e.StatusCode, message)
}

// Sender sends files to one LocalSend receiver.
type Sender struct {
	identity *security.Identity
	info     v2.DeviceInfo
	log      *slog.Logger
}

// NewSender validates the sender identity and device information.
func NewSender(identity *security.Identity, info v2.DeviceInfo, logger *slog.Logger) (*Sender, error) {
	if identity == nil {
		return nil, fmt.Errorf("identity is required")
	}
	if err := info.Validate(); err != nil {
		return nil, fmt.Errorf("invalid sender info: %w", err)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Sender{identity: identity, info: info, log: logger}, nil
}

// Send uploads sequentially and cancels the session on failure or cancellation.
func (s *Sender) Send(ctx context.Context, target Target, paths []string, onEvent func(SendEvent)) (SendResult, error) {
	var result SendResult
	emit := func(event SendEvent) {
		if onEvent != nil {
			onEvent(event)
		}
	}
	addressString := func() string {
		if result.Address.valid() {
			return result.Address.String()
		}
		return ""
	}
	fail := func(err error) (SendResult, error) {
		state := SendFailed
		if ctx.Err() != nil {
			state = SendCancelled
		}
		emit(SendEvent{State: state, Address: addressString(), Err: err})
		return result, err
	}

	if len(paths) == 0 {
		return fail(fmt.Errorf("no files to send"))
	}
	target.Fingerprint = strings.ToUpper(strings.TrimSpace(target.Fingerprint))
	if err := target.Validate(); err != nil {
		return fail(err)
	}

	address, client, err := s.preflight(ctx, target)
	if err != nil {
		return fail(err)
	}
	result.Address = address
	defer client.CloseIdleConnections()
	emit(SendEvent{State: SendPreparing, Address: address.String()})

	files, err := prepareSendFiles(ctx, paths)
	if err != nil {
		return fail(err)
	}

	prepared, err := s.prepareUpload(ctx, client, address, files)
	if err != nil {
		return fail(err)
	}
	result.SessionID = prepared.sessionID
	if prepared.noUpload {
		emit(SendEvent{State: SendCompleted, Address: address.String()})
		return result, nil
	}
	result.Files = make([]FileResult, len(files))
	for index, file := range files {
		result.Files[index] = FileResult{
			ID:       file.meta.ID,
			FileName: file.meta.FileName,
			Size:     file.meta.Size,
		}
	}
	if err := validateTokens(files, prepared.tokens); err != nil {
		s.cancelSession(client, address, prepared.sessionID)
		return fail(err)
	}

	for index, file := range files {
		if err := ctx.Err(); err != nil {
			s.cancelSession(client, address, prepared.sessionID)
			emit(SendEvent{State: SendCancelled, Address: address.String(), Err: err})
			return result, err
		}

		bytesSent, err := s.uploadFile(ctx, client, address, prepared.sessionID, file, prepared.tokens[file.meta.ID], emit)
		result.Files[index].Bytes = bytesSent
		if err != nil {
			result.Files[index].Err = err
			s.cancelSession(client, address, prepared.sessionID)
			return fail(err)
		}
		result.Files[index].Uploaded = true
		result.Files[index].Bytes = file.size
		emit(SendEvent{
			State:    SendFileDone,
			FileID:   file.meta.ID,
			FileName: file.meta.FileName,
			Bytes:    file.size,
			Total:    file.size,
			Address:  address.String(),
		})
	}

	emit(SendEvent{State: SendCompleted, Address: address.String()})
	return result, nil
}

func (s *Sender) preflight(ctx context.Context, target Target) (Address, *http.Client, error) {
	addresses := target.Addresses
	hasHTTPS := false
	for _, address := range addresses {
		if address.Protocol == v2.ProtocolHTTPS {
			hasHTTPS = true
			break
		}
	}
	if hasHTTPS {
		filtered := make([]Address, 0, len(addresses))
		for _, address := range addresses {
			if address.Protocol == v2.ProtocolHTTPS {
				filtered = append(filtered, address)
			}
		}
		addresses = filtered
	}

	var errs []error
	for _, address := range addresses {
		client := s.clientFor(address, target)
		requestCtx, cancel := context.WithTimeout(ctx, sendPreflightTimeout)
		request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, address.baseURL()+v2.InfoPath, nil)
		if err != nil {
			cancel()
			client.CloseIdleConnections()
			errs = append(errs, fmt.Errorf("%s: %w", address, err))
			continue
		}
		response, err := client.Do(request)
		cancel()
		if err != nil {
			client.CloseIdleConnections()
			errs = append(errs, fmt.Errorf("%s: %w", address, err))
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxSendResponseBody))
		_ = response.Body.Close()
		switch response.StatusCode {
		case http.StatusOK, http.StatusNoContent, http.StatusNotFound, http.StatusMethodNotAllowed:
			return address, client, nil
		default:
			client.CloseIdleConnections()
			errs = append(errs, fmt.Errorf("%s: /info returned HTTP %d", address, response.StatusCode))
		}
	}
	if len(errs) == 0 {
		return Address{}, nil, fmt.Errorf("target has no usable address")
	}
	return Address{}, nil, fmt.Errorf("no reachable target address: %w", errors.Join(errs...))
}

func (s *Sender) clientFor(address Address, target Target) *http.Client {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: sendResponseHeaderTimeout,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          2,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
	}
	if address.Protocol == v2.ProtocolHTTPS {
		transport.TLSClientConfig = security.PinnedClientTLSConfig(s.identity, target.Fingerprint)
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type preparedFile struct {
	path    string
	meta    v2.FileMetadata
	size    int64
	modTime time.Time
}

func prepareSendFiles(ctx context.Context, paths []string) ([]preparedFile, error) {
	files := make([]preparedFile, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file", path)
		}
		name := filepath.Base(path)
		sha, size, modTime, err := hashSendFile(ctx, path)
		if err != nil {
			return nil, err
		}
		id, err := randomHex(16)
		if err != nil {
			return nil, fmt.Errorf("generate file id: %w", err)
		}
		fileType := mime.TypeByExtension(filepath.Ext(name))
		if fileType == "" {
			fileType = "application/octet-stream"
		}
		meta := v2.FileMetadata{
			ID:       id,
			FileName: name,
			Size:     uint64(size),
			FileType: fileType,
			SHA256:   sha,
		}
		if err := meta.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		files = append(files, preparedFile{
			path:    path,
			meta:    meta,
			size:    size,
			modTime: modTime,
		})
	}
	return files, nil
}

func hashSendFile(ctx context.Context, path string) (string, int64, time.Time, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, time.Time{}, fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	before, err := file.Stat()
	if err != nil {
		return "", 0, time.Time{}, fmt.Errorf("%s: %w", path, err)
	}
	if !before.Mode().IsRegular() {
		return "", 0, time.Time{}, fmt.Errorf("%s: not a regular file", path)
	}

	hasher := sha256.New()
	buffer := *sendHashBufferPool.Get().(*[]byte)
	defer sendHashBufferPool.Put(&buffer)
	for {
		if err := ctx.Err(); err != nil {
			return "", 0, time.Time{}, err
		}
		n, readErr := file.Read(buffer)
		if n > 0 {
			_, _ = hasher.Write(buffer[:n])
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, time.Time{}, fmt.Errorf("%s: read: %w", path, readErr)
		}
	}

	after, err := file.Stat()
	if err != nil {
		return "", 0, time.Time{}, fmt.Errorf("%s: stat: %w", path, err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return "", 0, time.Time{}, fmt.Errorf("%s: file changed while hashing", path)
	}
	return hex.EncodeToString(hasher.Sum(nil)), before.Size(), before.ModTime(), nil
}

type prepareResult struct {
	sessionID string
	tokens    map[string]string
	noUpload  bool
}

func (s *Sender) prepareUpload(ctx context.Context, client *http.Client, address Address, files []preparedFile) (prepareResult, error) {
	fileMap := make(map[string]v2.FileMetadata, len(files))
	for _, file := range files {
		fileMap[file.meta.ID] = file.meta
	}
	requestBody := v2.PrepareUploadRequest{Info: s.info, Files: fileMap}
	if err := requestBody.Validate(); err != nil {
		return prepareResult{}, fmt.Errorf("prepare-upload request: %w", err)
	}
	payload, err := json.Marshal(requestBody)
	if err != nil {
		return prepareResult{}, fmt.Errorf("encode prepare-upload request: %w", err)
	}

	requestCtx, cancel := context.WithTimeout(ctx, sendPrepareTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, address.baseURL()+v2.PrepareUploadPath, bytes.NewReader(payload))
	if err != nil {
		return prepareResult{}, fmt.Errorf("create prepare-upload request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return prepareResult{}, fmt.Errorf("prepare-upload: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSendResponseBody+1))
	if err != nil {
		return prepareResult{}, fmt.Errorf("read prepare-upload response: %w", err)
	}
	if len(body) > maxSendResponseBody {
		return prepareResult{}, fmt.Errorf("prepare-upload response exceeds %d bytes", maxSendResponseBody)
	}
	if response.StatusCode == http.StatusNoContent {
		return prepareResult{noUpload: true}, nil
	}
	if response.StatusCode != http.StatusOK {
		return prepareResult{}, &StatusError{
			Operation:  "prepare-upload",
			StatusCode: response.StatusCode,
			Body:       string(body),
		}
	}
	prepared, err := v2.DecodePrepareUploadResponse(body)
	if err != nil {
		return prepareResult{}, err
	}
	return prepareResult{sessionID: prepared.SessionID, tokens: prepared.Files}, nil
}

func validateTokens(files []preparedFile, tokens map[string]string) error {
	if len(tokens) != len(files) {
		return fmt.Errorf("prepare-upload accepted %d of %d files", len(tokens), len(files))
	}
	for _, file := range files {
		if tokens[file.meta.ID] == "" {
			return fmt.Errorf("prepare-upload did not return a token for %q", file.meta.FileName)
		}
	}
	return nil
}

func (s *Sender) uploadFile(ctx context.Context, client *http.Client, address Address, sessionID string, file preparedFile, token string, emit func(SendEvent)) (int64, error) {
	handle, err := os.Open(file.path)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", file.path, err)
	}
	defer func() { _ = handle.Close() }()

	info, err := handle.Stat()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", file.path, err)
	}
	if info.Size() != file.size || !info.ModTime().Equal(file.modTime) {
		return 0, fmt.Errorf("%s: file changed after prepare", file.path)
	}

	query := url.Values{}
	query.Set("sessionId", sessionID)
	query.Set("fileId", file.meta.ID)
	query.Set("token", token)
	targetURL := address.baseURL() + v2.UploadPath + "?" + query.Encode()

	var sent atomic.Int64
	reader := &progressReader{ctx: ctx, reader: handle, sent: &sent}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, reader)
	if err != nil {
		return 0, fmt.Errorf("create upload request: %w", err)
	}
	// Set length explicitly; empty files need NoBody to send Content-Length: 0.
	if file.size == 0 {
		request.Body = http.NoBody
		request.ContentLength = 0
	} else {
		request.ContentLength = file.size
	}
	request.Header.Set("Content-Type", "application/octet-stream")

	emit(SendEvent{
		State:    SendUploading,
		FileID:   file.meta.ID,
		FileName: file.meta.FileName,
		Bytes:    0,
		Total:    file.size,
		Address:  address.String(),
	})

	done := make(chan error, 1)
	go func() {
		response, err := client.Do(request)
		if err != nil {
			done <- fmt.Errorf("upload %q: %w", file.meta.FileName, err)
			return
		}
		defer response.Body.Close()
		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxSendResponseBody+1))
		if readErr != nil {
			done <- fmt.Errorf("upload %q: read response: %w", file.meta.FileName, readErr)
			return
		}
		if response.StatusCode != http.StatusOK {
			done <- &StatusError{
				Operation:  "upload",
				StatusCode: response.StatusCode,
				FileName:   file.meta.FileName,
				Body:       string(body),
			}
			return
		}
		done <- nil
	}()

	ticker := time.NewTicker(sendProgressInterval)
	defer ticker.Stop()
	lastReported := int64(-1)
	for {
		select {
		case err := <-done:
			if err != nil {
				return sent.Load(), err
			}
			return file.size, nil
		case <-ticker.C:
			current := sent.Load()
			if current != lastReported {
				lastReported = current
				emit(SendEvent{
					State:    SendUploading,
					FileID:   file.meta.ID,
					FileName: file.meta.FileName,
					Bytes:    current,
					Total:    file.size,
					Address:  address.String(),
				})
			}
		case <-ctx.Done():
			return sent.Load(), ctx.Err()
		}
	}
}

func (s *Sender) cancelSession(client *http.Client, address Address, sessionID string) {
	if sessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sendCancelTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address.baseURL()+v2.CancelPath+"?sessionId="+url.QueryEscape(sessionID), nil)
	if err != nil {
		s.log.Warn("Could not create cancel request", "session_id", sessionID, "error", err)
		return
	}
	response, err := client.Do(request)
	if err != nil {
		s.log.Warn("Could not cancel transfer session", "session_id", sessionID, "error", err)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxSendResponseBody))
	_ = response.Body.Close()
}

type progressReader struct {
	ctx    context.Context
	reader io.Reader
	sent   *atomic.Int64
}

func (r *progressReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.sent.Add(int64(n))
	}
	return n, err
}
