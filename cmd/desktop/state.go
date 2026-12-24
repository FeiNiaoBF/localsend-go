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

	app     *app.App
	win     *mygo.Window
	stopApp context.CancelFunc
	version string
	// cfg holds the latest saved settings. The running receiver keeps its
	// original destination until the next launch.
	receiveDir string
	cfg        desktopConfig
	selected   []selectedFile
	// target is the device the next send goes to, by deviceSendKey. Clicking a
	// card selects it; only the send button starts a transfer, so a misclick
	// cannot put a file on someone else's machine.
	target  string
	sends   map[string]*sendState
	notice  string
	offerID string

	settingsOpen bool
	settings     settingsForm

	// searchUntil is when the empty device panel's search window runs out;
	// refreshPending reopens it on the next frame, counted from that frame's
	// clock so the page needs no wall clock of its own.
	searchUntil    time.Time
	refreshPending bool
}

type selectedFile struct {
	Path string
	Name string
	Size int64
	Err  string
}

type sendState struct {
	cancel context.CancelFunc

	alias      string
	address    string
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
	alias      string
	address    string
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

const (
	// searchWindow is how long the empty device panel spins before it says
	// nothing was found and offers a refresh. A LocalSend peer answers an
	// announcement within a couple of seconds, so a shorter wait would flip
	// to the still hint on a network where someone is still about to reply.
	// It is under the ten seconds a person waits at startup, which includes
	// the time the window takes to come up before the first frame.
	searchWindow = 8 * time.Second
	// desktopAnnounceInterval is how often the desktop repeats its multicast
	// announcement; it also enables expiry of devices that stopped answering.
	desktopAnnounceInterval = 30 * time.Second
)

// desktopAppConfig is what the desktop hands app.NewUI. The announce interval
// stays positive: without it discovery announces only in its startup burst
// and never expires a device.
func desktopAppConfig(cfg desktopConfig) app.UIConfig {
	return app.UIConfig{
		Alias:            cfg.Alias,
		ReceiveDir:       cfg.ReceiveDir,
		ReceiveApproval:  approvalFromString(cfg.ReceiveApproval),
		OfferTimeout:     30 * time.Second,
		AnnounceInterval: desktopAnnounceInterval,
	}
}

func newHomeState() (*HomeViewState, error) {
	cfg, cfgErr := loadDesktopConfig()
	application, err := app.NewUI(desktopAppConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("create app: %w", err)
	}

	s := &HomeViewState{
		app:        application,
		version:    desktopVersion(version, mygo.App.Version()),
		receiveDir: cfg.ReceiveDir,
		cfg:        cfg,
		sends:      make(map[string]*sendState),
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

func (s *HomeViewState) showWindow() {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	if win == nil {
		return
	}
	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Focus()
}

func (s *HomeViewState) showWindowForOffer() {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	if win == nil {
		return
	}
	if !win.IsVisible() || win.IsMinimized() {
		s.showWindow()
	}
}

func (s *HomeViewState) watchDevices() {
	for range s.app.Events() {
		s.winInvalidate()
	}
}

func (s *HomeViewState) watchReceive() {
	for event := range s.app.ReceiveEvents() {
		s.handleReceiveEvent(event)
		s.winInvalidate()
	}
}

func (s *HomeViewState) handleReceiveEvent(event app.ReceiveEvent) {
	showOffer := false
	s.mu.Lock()
	switch event.State {
	case app.ReceiveOffered:
		if s.offerID == "" {
			s.offerID = event.SessionID
		}
		showOffer = true
	case app.ReceiveCancelled, app.ReceiveFailed, app.ReceiveSessionDone:
		if s.offerID == event.SessionID {
			s.offerID = ""
			s.notice = "接收请求已取消或超时"
		}
	case app.ReceiveRejected:
		if s.offerID == event.SessionID {
			s.offerID = ""
		}
	}
	s.mu.Unlock()
	if showOffer {
		s.showWindowForOffer()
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

// searchLeft reports how much of the empty panel's search window is left at
// now. The window opens the first time the list is empty after holding a
// device, and again after a refresh; once it has run out the panel stays on
// the still hint until the user asks again. A listed device closes it, so
// the next empty list searches afresh.
func (s *HomeViewState) searchLeft(rows int, now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rows > 0 {
		s.searchUntil = time.Time{}
		s.refreshPending = false
		return 0
	}
	if s.refreshPending || s.searchUntil.IsZero() {
		s.refreshPending = false
		s.searchUntil = now.Add(searchWindow)
		return searchWindow
	}
	left := s.searchUntil.Sub(now)
	if left <= 0 {
		return 0
	}
	return left
}

// refreshDevices reopens the empty panel's search window and announces now,
// so a peer whose heartbeat was missed answers without waiting for the next
// one.
func (s *HomeViewState) refreshDevices() {
	s.mu.Lock()
	s.refreshPending = true
	application := s.app
	s.mu.Unlock()
	if application != nil {
		if err := application.Announce(); err != nil {
			s.setNotice(fmt.Sprintf("无法发送搜索公告：%v", err))
		}
	}
	s.winInvalidate()
}

func (s *HomeViewState) pickFiles() {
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
	s.addFiles(paths)
}

// A drop and the native picker both extend the queue. Read metadata outside
// the lock so a slow drive cannot block the transfer callbacks.
func (s *HomeViewState) addFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	files := s.snapshotSelected()
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		seen[file.Path] = struct{}{}
	}
	var skipped int
	for _, path := range paths {
		path = filepath.Clean(path)
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			skipped++
			continue
		}
		files = append(files, selectedFile{
			Path: path,
			Name: filepath.Base(path),
			Size: info.Size(),
		})
	}
	s.mu.Lock()
	s.selected = files
	if skipped > 0 {
		s.notice = fmt.Sprintf("已跳过 %d 个文件夹或不可用的文件", skipped)
	}
	s.mu.Unlock()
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

// selectTarget makes key the device the send button will use. Selecting the
// current target again keeps it; a running transfer on that device is not
// touched, so switching targets only redirects the next send.
func (s *HomeViewState) selectTarget(key string) {
	s.mu.Lock()
	s.target = key
	s.mu.Unlock()
	s.winInvalidate()
}

// sendTo starts a send to the given device. It is the only path from the UI
// into startSend, which is why a card click cannot send by accident.
func (s *HomeViewState) sendTo(device app.Device) {
	s.startSend(device)
}

func (s *HomeViewState) startSend(device app.Device) {
	key := deviceSendKey(device)
	if key == "" {
		s.setNotice("目标设备没有可用的指纹或别名")
		return
	}
	ref := key
	resolveFingerprint := ""
	for _, address := range device.Addresses {
		if address.Protocol == app.ProtocolHTTPS {
			resolveFingerprint = device.Fingerprint
			break
		}
	}

	s.mu.Lock()
	if existing := s.sends[key]; existing != nil {
		if existing.state == app.SendPreparing || existing.state == app.SendUploading || existing.cancelling {
			s.mu.Unlock()
			return
		}
	}
	s.mu.Unlock()

	files, invalid := s.validateSelectedFiles()
	if len(invalid) > 0 {
		s.setNotice(fmt.Sprintf("以下文件已失效，请先移除：%s", strings.Join(invalid, "、")))
		return
	}
	if len(files) == 0 {
		s.setNotice("请先选择要发送的文件")
		return
	}

	s.mu.Lock()
	if existing := s.sends[key]; existing != nil {
		if existing.state == app.SendPreparing || existing.state == app.SendUploading || existing.cancelling {
			s.mu.Unlock()
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.sends[key] = &sendState{
		cancel:  cancel,
		alias:   device.Alias,
		address: deviceIP(device),
		state:   app.SendPreparing,
	}
	s.notice = ""
	s.mu.Unlock()
	s.winInvalidate()

	go s.runSend(ctx, key, ref, resolveFingerprint, files)
}

func (s *HomeViewState) validateSelectedFiles() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	paths := make([]string, 0, len(s.selected))
	invalid := make([]string, 0)
	for i := range s.selected {
		file := &s.selected[i]
		info, err := os.Stat(file.Path)
		if err != nil || !info.Mode().IsRegular() {
			file.Err = "文件已不存在或不是文件"
			invalid = append(invalid, file.Name)
			continue
		}
		file.Err = ""
		file.Size = info.Size()
		paths = append(paths, file.Path)
	}
	return paths, invalid
}

func (s *HomeViewState) reconcileDevices(devices []app.Device) {
	present := make(map[string]struct{}, len(devices))
	for _, device := range devices {
		key := deviceSendKey(device)
		if key != "" {
			present[key] = struct{}{}
		}
	}
	var cancels []context.CancelFunc
	s.mu.Lock()
	for key, send := range s.sends {
		if _, ok := present[key]; ok {
			continue
		}
		if send.state == app.SendPreparing || send.state == app.SendUploading || send.cancelling {
			if send.cancel != nil {
				cancels = append(cancels, send.cancel)
				send.cancel = nil
			}
			send.state = app.SendFailed
			send.err = "目标设备已离线"
			send.cancelling = false
			s.notice = "目标设备已离线"
		}
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (s *HomeViewState) observeOffers(offers []app.ReceiveSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(offers) == 0 {
		if s.offerID != "" {
			s.offerID = ""
			s.notice = "接收请求已取消或超时"
		}
		return
	}
	if s.offerID == "" {
		s.offerID = offers[0].ID
		return
	}
	for _, offer := range offers {
		if offer.ID == s.offerID {
			return
		}
	}
	s.offerID = offers[0].ID
	s.notice = "之前的接收请求已失效，已切换到下一个请求"
}

func deviceSendKey(device app.Device) string {
	if device.Fingerprint != "" {
		return device.Fingerprint
	}
	return device.Alias
}

func terminalSendState(state app.SendState) bool {
	return state == app.SendCompleted || state == app.SendCancelled || state == app.SendFailed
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
	if send == nil || terminalSendState(send.state) {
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
	if send.state == app.SendPreparing || send.state == app.SendUploading || send.cancelling || !terminalSendState(send.state) {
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

func (s *HomeViewState) pickReceiveDir() {
	s.mu.Lock()
	win := s.win
	s.mu.Unlock()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: win, Title: "选择接收目录", Directory: true,
		DefaultPath: s.settings.receiveDir,
	})
	if err != nil {
		s.settings.err = fmt.Sprintf("无法选择目录，%v", err)
	} else if len(paths) > 0 {
		s.settings.receiveDir = paths[0]
		s.settings.err = ""
	}
	s.winInvalidate()
}

func (s *HomeViewState) saveSettings() {
	form := s.settings
	cfg := desktopConfig{
		Alias:           strings.TrimSpace(form.alias),
		ReceiveDir:      strings.TrimSpace(form.receiveDir),
		ReceiveApproval: approvalString(approvalFromIndex(form.approvalIdx)),
	}
	if err := cfg.save(); err != nil {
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
	s.mu.Lock()
	if s.offerID == sessionID {
		s.offerID = ""
	}
	if err != nil {
		s.notice = fmt.Sprintf("接收请求已失效或已处理：%v", err)
	}
	s.mu.Unlock()
	s.winInvalidate()
}

func (s *HomeViewState) snapshotSelected() []selectedFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]selectedFile(nil), s.selected...)
}

func (s *HomeViewState) snapshotTarget() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target
}

func (s *HomeViewState) snapshotSends() map[string]sendSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]sendSnapshot, len(s.sends))
	for key, send := range s.sends {
		out[key] = sendSnapshot{
			alias:      send.alias,
			address:    send.address,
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

func (s *HomeViewState) snapshotSettingsOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settingsOpen
}
