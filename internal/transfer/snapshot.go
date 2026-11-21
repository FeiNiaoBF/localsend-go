package transfer

import "slices"

// Sessions returns a snapshot of active and recently completed receive
// sessions. Completed sessions remain until the existing session TTL expires;
// cancelled sessions are removed immediately. The returned slices and file
// entries are independent of internal session state.
func (s *Service) Sessions() []ReceiveSession {
	s.mu.Lock()
	sessions := make([]*session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()

	result := make([]ReceiveSession, 0, len(sessions))
	for _, sess := range sessions {
		snapshot := sess.snapshot()
		if snapshot.State == ReceiveCancelled {
			// Cancellation may remove the session just after the pointer was
			// copied. Do not expose a cancelled session as live state.
			continue
		}
		result = append(result, snapshot)
	}
	slices.SortFunc(result, func(a, b ReceiveSession) int {
		if c := a.Started.Compare(b.Started); c != 0 {
			return c
		}
		return compareStrings(a.ID, b.ID)
	})
	return result
}

func (s *session) snapshot() ReceiveSession {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := ReceiveSession{
		ID:                s.id,
		SenderAlias:       s.alias,
		SenderFingerprint: s.senderFingerprint,
		State:             s.state,
		Started:           s.createdAt,
		Updated:           s.lastActivity,
		Err:               s.stateErr,
		Files:             make([]ReceiveFile, 0, len(s.files)),
	}
	for fileID, file := range s.files {
		result.Files = append(result.Files, ReceiveFile{
			ID:    fileID,
			Name:  file.meta.FileName,
			Size:  file.meta.Size,
			Bytes: int64(file.received),
			State: fileStateName(file.state),
			Path:  file.finalPath,
			Err:   file.err,
		})
	}
	slices.SortFunc(result.Files, func(a, b ReceiveFile) int {
		return compareStrings(a.ID, b.ID)
	})
	return result
}

func fileStateName(state fileState) ReceiveFileState {
	switch state {
	case fileUploading:
		return ReceiveFileStateUploading
	case fileDone:
		return ReceiveFileStateDone
	case fileFailed:
		return ReceiveFileStateFailed
	default:
		return ReceiveFileStatePending
	}
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
