//go:build mygo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"localsend-go/internal/app"
)

type HomeViewState struct {
	mu sync.Mutex

	app      *app.App
	win      *mygo.Window
	stopApp  context.CancelFunc
	cfg      desktopConfig
	selected []selectedFile
	sends    map[string]*sendState
	notice   string

	settingsOpen bool
	settings     settingsForm
}

type selectedFile struct {
	Path string
	Name string
	Size int64
}

type sendState struct {
	cancel context.CancelFunc

	state      app.SendState
	file       string
	fileID     string
	bytes      int64
	total      int64
	rate       float64
	err        string
	cancelling bool

	lastAt    time.Time
	lastBytes int64
}

type sendSnapshot struct {
	state      app.SendState
	file       string
	bytes      int64
	total      int64
	rate       float64
	err        string
	cancelling bool
}

type settingsForm struct {
	alias       string
	receiveDir  string
	approvalIdx int
	err         string
}

func newHomeState() (*HomeViewState, error) {
	cfg, cfgErr := loadDesktopConfig()
	application, err := app.NewUI(app.UIConfig{
		Alias:           cfg.Alias,
		ReceiveDir:      cfg.ReceiveDir,
		ReceiveApproval: approvalFromString(cfg.ReceiveApproval),
		OfferTimeout:    30 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("create app: %w", err)
	}

	s := &HomeViewState{
		app:   application,
		cfg:   cfg,
		sends: make(map[string]*sendState),
		settings: settingsForm{
			alias:       cfg.Alias,
			receiveDir:  cfg.ReceiveDir,
			approvalIdx: approvalIndex(approvalFromString(cfg.ReceiveApproval)),
		},
	}
	if cfgErr != nil {
		s.notice = fmt.Sprintf("配置读取失败，已使用默认设置：%v", cfgErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.stopApp = cancel
	go func() {
		if err := application.Run(ctx); err != nil {
			s.setNotice(fmt.Sprintf("应用已停止：%v", err))
		}
	}()
	go s.watchDevices()
	go s.watchReceive()
	return s, nil
}

func (s *HomeViewState) stop() {
	if s.stopApp != nil {
		s.stopApp()
	}
	s.cancelAllSends()
}

func (s *HomeViewState) watchDevices() {
	for range s.app.Events() {
		s.winInvalidate()
	}
}

func (s *HomeViewState) watchReceive() {
	for range s.app.ReceiveEvents() {
		s.winInvalidate()
	}
}

func (s *HomeViewState) winInvalidate() {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	if win != nil {
		win.Invalidate()
	}
}

func (s *HomeViewState) setNotice(notice string) {
	s.mu.Lock()
	s.notice = notice
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) currentAlias() string {
	return s.app.Info().Alias
}

func (s *HomeViewState) pickFiles(appendToSelection bool) {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:   win,
		Title:    "选择要发送的文件",
		Multiple: true,
	})
	if err != nil {
		s.setNotice(fmt.Sprintf("打开文件选择器失败：%v", err))
		return
	}
	if len(paths) == 0 {
		return
	}

	s.mu.Lock()
	if !appendToSelection {
		s.selected = nil
	}
	seen := make(map[string]struct{}, len(s.selected))
	for _, file := range s.selected {
		seen[file.Path] = struct{}{}
	}
	var skipped []string
	for _, path := range paths {
		path = filepath.Clean(path)
		if _, ok := seen[path]; ok {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			skipped = append(skipped, filepath.Base(path))
			continue
		}
		seen[path] = struct{}{}
		s.selected = append(s.selected, selectedFile{
			Path: path,
			Name: filepath.Base(path),
			Size: info.Size(),
		})
	}
	s.mu.Unlock()
	if len(skipped) > 0 {
		s.setNotice(fmt.Sprintf("已跳过不可用文件：%s", strings.Join(skipped, "、")))
	}
	s.winInvalidate()
}

func (s *HomeViewState) removeFile(path string) {
	s.mu.Lock()
	filtered := s.selected[:0]
	for _, file := range s.selected {
		if file.Path != path {
			filtered = append(filtered, file)
		}
	}
	s.selected = filtered
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) clearFiles() {
	s.mu.Lock()
	s.selected = nil
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) startSend(device app.Device) {
	fingerprint := device.Fingerprint
	if fingerprint == "" {
		fingerprint = device.Alias
	}
	ref := fingerprint
	if ref == "" {
		s.setNotice("目标设备没有可用的指纹或别名")
		return
	}
	resolveFingerprint := ""
	for _, address := range device.Addresses {
		if address.Protocol == app.ProtocolHTTPS {
			resolveFingerprint = device.Fingerprint
			break
		}
	}

	s.mu.Lock()
	if existing := s.sends[fingerprint]; existing != nil {
		if existing.state == app.SendPreparing || existing.state == app.SendUploading || existing.cancelling {
			s.mu.Unlock()
			return
		}
	}
	if len(s.selected) == 0 {
		s.notice = "请先在左侧选择要发送的文件"
		s.mu.Unlock()
		s.winInvalidate()
		return
	}
	files := make([]string, len(s.selected))
	for i, file := range s.selected {
		files[i] = file.Path
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.sends[fingerprint] = &sendState{
		cancel: cancel,
		state:  app.SendPreparing,
	}
	s.notice = ""
	s.mu.Unlock()
	s.winInvalidate()

	go s.runSend(ctx, fingerprint, ref, resolveFingerprint, files)
}

func (s *HomeViewState) runSend(ctx context.Context, key, ref, fingerprint string, files []string) {
	target, err := s.app.ResolveTarget(ctx, ref, fingerprint, 10*time.Second)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			s.finishCancelled(key)
		} else {
			s.failSend(key, fmt.Errorf("解析目标设备：%w", err))
		}
		return
	}
	_, err = s.app.Send(ctx, target, files, func(event app.SendEvent) {
		s.onSendEvent(key, event)
	})
	if err == nil {
		return
	}
	if errors.Is(err, context.Canceled) {
		s.finishCancelled(key)
		return
	}
	s.failSend(key, err)
}

func (s *HomeViewState) onSendEvent(key string, event app.SendEvent) {
	now := time.Now()
	s.mu.Lock()
	send := s.sends[key]
	if send == nil {
		s.mu.Unlock()
		return
	}
	switch event.State {
	case app.SendPreparing:
		send.state = app.SendPreparing
		send.file = ""
		send.bytes = 0
		send.total = 0
		send.rate = 0
		send.lastAt = time.Time{}
	case app.SendUploading:
		if send.fileID != event.FileID {
			send.fileID = event.FileID
			send.lastAt = now
			send.lastBytes = event.Bytes
			send.rate = 0
		} else if !send.lastAt.IsZero() {
			elapsed := now.Sub(send.lastAt).Seconds()
			if elapsed >= 0.15 {
				delta := event.Bytes - send.lastBytes
				if delta >= 0 {
					send.rate = float64(delta) / elapsed
				}
				send.lastAt = now
				send.lastBytes = event.Bytes
			}
		}
		send.state = app.SendUploading
		send.file = event.FileName
		send.bytes = event.Bytes
		send.total = event.Total
	case app.SendFileDone:
		send.file = event.FileName
		send.bytes = event.Bytes
		if event.Total > 0 {
			send.total = event.Total
		}
	case app.SendCompleted:
		send.state = app.SendCompleted
		send.cancel = nil
		send.cancelling = false
		send.err = ""
	case app.SendCancelled:
		send.state = app.SendCancelled
		send.cancel = nil
		send.cancelling = false
		send.err = ""
	case app.SendFailed:
		send.state = app.SendFailed
		send.cancel = nil
		send.cancelling = false
		if event.Err != nil {
			send.err = event.Err.Error()
		} else {
			send.err = "发送失败"
		}
	}
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) failSend(key string, err error) {
	s.mu.Lock()
	send := s.sends[key]
	if send == nil || send.state == app.SendCompleted || send.state == app.SendCancelled || send.state == app.SendFailed {
		s.mu.Unlock()
		return
	}
	send.state = app.SendFailed
	send.err = err.Error()
	send.cancel = nil
	send.cancelling = false
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) finishCancelled(key string) {
	s.mu.Lock()
	send := s.sends[key]
	if send == nil || send.state == app.SendCompleted || send.state == app.SendCancelled || send.state == app.SendFailed {
		s.mu.Unlock()
		return
	}
	send.state = app.SendCancelled
	send.cancel = nil
	send.cancelling = false
	send.err = ""
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) cancelSend(key string) {
	s.mu.Lock()
	send := s.sends[key]
	if send == nil || send.cancel == nil || send.cancelling {
		s.mu.Unlock()
		return
	}
	cancel := send.cancel
	send.cancelling = true
	s.mu.Unlock()
	cancel()
	s.winInvalidate()
}

func (s *HomeViewState) resetSend(key string) {
	s.mu.Lock()
	send := s.sends[key]
	if send == nil {
		s.mu.Unlock()
		return
	}
	if send.state == app.SendPreparing || send.state == app.SendUploading || send.cancelling {
		s.mu.Unlock()
		return
	}
	delete(s.sends, key)
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) cancelAllSends() {
	s.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.sends))
	for _, send := range s.sends {
		if send.cancel != nil {
			cancels = append(cancels, send.cancel)
		}
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (s *HomeViewState) openSettings() {
	s.settings = settingsForm{
		alias:       s.cfg.Alias,
		receiveDir:  s.cfg.ReceiveDir,
		approvalIdx: approvalIndex(approvalFromString(s.cfg.ReceiveApproval)),
	}
	s.settingsOpen = true
	s.winInvalidate()
}

func (s *HomeViewState) saveSettings() {
	form := s.settings
	cfg := desktopConfig{
		Alias:           strings.TrimSpace(form.alias),
		ReceiveDir:      strings.TrimSpace(form.receiveDir),
		ReceiveApproval: approvalString(approvalFromIndex(form.approvalIdx)),
	}
	if err := saveDesktopConfig(cfg); err != nil {
		s.settings.err = err.Error()
		s.winInvalidate()
		return
	}
	s.cfg = cfg
	s.settingsOpen = false
	s.setNotice("配置已保存，重启应用后生效")
}

func (s *HomeViewState) answerOffer(sessionID string, accept bool) {
	var err error
	if accept {
		err = s.app.AcceptTransfer(sessionID)
	} else {
		err = s.app.RejectTransfer(sessionID)
	}
	if err != nil {
		s.setNotice(fmt.Sprintf("处理接收请求失败：%v", err))
		return
	}
	s.winInvalidate()
}

func (s *HomeViewState) snapshotSelected() []selectedFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]selectedFile(nil), s.selected...)
}

func (s *HomeViewState) snapshotSends() map[string]sendSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]sendSnapshot, len(s.sends))
	for key, send := range s.sends {
		out[key] = sendSnapshot{
			state:      send.state,
			file:       send.file,
			bytes:      send.bytes,
			total:      send.total,
			rate:       send.rate,
			err:        send.err,
			cancelling: send.cancelling,
		}
	}
	return out
}

func (s *HomeViewState) takeNotice() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notice
}
