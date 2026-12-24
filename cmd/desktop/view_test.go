//go:build mygo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"localsend-go/internal/app"
)

// renderPageModel draws one frame from a hand-written model. The render path
// never reads the app or the mutex, so a zero HomeViewState is enough; the
// callbacks it registers are not clicked here.
func renderPageModel(t *testing.T, width, height int, m pageModel) *ui.Tester {
	t.Helper()
	s := &HomeViewState{}
	tester := ui.NewTester(func(c *ui.Context) {
		s.renderPage(c, m)
	}, width, height)
	tester.Frame()
	return tester
}

func TestTopBarNamesOnlyTheDevice(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{alias: "DESKTOP-LK0TT01"})

	if !tester.HasText("DESKTOP-LK0TT01") {
		t.Errorf("top bar does not name the device; texts = %v", tester.Texts())
	}
	for _, unwanted := range []string{"端口", "每次询问", "自动接收", "拒绝接收"} {
		if tester.HasText(unwanted) {
			t.Errorf("the page still shows the setting %q; texts = %v", unwanted, tester.Texts())
		}
	}
}

func TestPageFollowsAppearanceChanges(t *testing.T) {
	s := &HomeViewState{}
	var theme *ui.Theme
	tester := ui.NewTester(func(c *ui.Context) {
		s.renderPage(c, pageModel{searchOver: true})
		theme = c.Theme()
	}, 1020, 640)
	light := theme
	if light.Dark || light.Surface.A != 255 || light.Text.R >= light.Surface.R {
		t.Fatal("expected dark text on a solid light panel")
	}
	tester.SetDark(true)
	if !theme.Dark || theme.Surface.A != 255 || theme.Text.R <= theme.Surface.R {
		t.Fatal("expected light text on a solid dark panel")
	}
	yellow := ui.RGB(255, 240, 0)
	tester.SetPreferences(ui.Preferences{Accent: yellow, ReduceTransparency: true})
	if theme.Background.A != 255 || theme.Accent != yellow || theme.AccentText.R >= 128 {
		t.Fatal("expected an opaque background and dark text on a yellow accent")
	}
	tester.SetDark(false)
	tester.SetPreferences(ui.Preferences{Accent: ui.RGB(0, 0, 0), HighContrast: true})
	if theme.Dark || theme.Background.A != 255 || theme.AccentText.R <= 128 {
		t.Fatal("expected opaque high contrast mode and light text on black")
	}
}

// The corner used to hold a green dot labelled 在线, which was true whenever the
// window was open and so told the user nothing. A dot that never changes is
// worse than no dot: it reads as a control.
func TestTopBarHasNoAlwaysOnPresenceDot(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{alias: "This-PC"})

	for _, text := range tester.Texts() {
		if text == "在线" {
			t.Errorf("the top bar still draws a presence dot; texts = %v", tester.Texts())
		}
	}
}

func TestEmptyDeviceListShowsSearchingState(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{alias: "This-PC"})

	for _, want := range []string{"附近设备 (0)", "正在搜索附近设备…", "准备发送", "选择文件", "This-PC"} {
		if !tester.HasText(want) {
			t.Errorf("empty frame is missing %q; texts = %v", want, tester.Texts())
		}
	}
}

// hasRole reports whether the last frame puts an element of role r in the
// accessibility tree. The Spinner has no text of its own, so the progress
// role is how a test sees it.
func hasRole(tester *ui.Tester, role ui.Role) bool {
	for _, a := range tester.AccessAll() {
		if a.Role == role {
			return true
		}
	}
	return false
}

// The empty panel used to spin forever with nothing to press. Once the search
// window runs out the spinner is gone, replaced by a still hint and a refresh
// control; while the window is open the panel still says it is searching.
func TestEmptyDeviceListStopsSpinningAfterTheSearchWindow(t *testing.T) {
	searching := renderPageModel(t, 1180, 760, pageModel{alias: "This-PC", searchLeft: time.Second})
	if !hasRole(searching, ui.RoleProgress) {
		t.Errorf("the searching state draws no spinner; texts = %v", searching.Texts())
	}

	over := renderPageModel(t, 1180, 760, pageModel{alias: "This-PC", searchOver: true})
	if hasRole(over, ui.RoleProgress) {
		t.Errorf("the timed-out state still draws a spinner; texts = %v", over.Texts())
	}
	if over.HasText("正在搜索附近设备…") {
		t.Errorf("the timed-out state still says it is searching; texts = %v", over.Texts())
	}
	for _, want := range []string{"附近设备 (0)", "附近没有发现设备", "刷新"} {
		if !over.HasText(want) {
			t.Errorf("the timed-out state is missing %q; texts = %v", want, over.Texts())
		}
	}
}

// The searching frame asks for one more frame when its window runs out, so
// the panel leaves the spinner on its own without a device event: the page
// is driven only by its clock, which the Tester advances.
func TestEmptyPanelLeavesTheSpinnerWhenTheSearchWindowRunsOut(t *testing.T) {
	isolateDesktopConfigEnv(t)
	application, err := app.NewUI(app.UIConfig{Alias: "This-PC"})
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	t.Cleanup(func() { _ = application.Close() })

	s := &HomeViewState{app: application}
	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tester := ui.NewTesterWith(s.view, 1180, 760, ui.TesterOptions{Now: start})

	if !hasRole(tester, ui.RoleProgress) {
		t.Fatalf("the empty panel does not spin at startup; texts = %v", tester.Texts())
	}
	tester.Advance(searchWindow - time.Second)
	if !hasRole(tester, ui.RoleProgress) {
		t.Errorf("the panel left the searching state before the window ran out; texts = %v", tester.Texts())
	}
	tester.Advance(time.Second)
	if hasRole(tester, ui.RoleProgress) {
		t.Errorf("the panel still spins after the window ran out; texts = %v", tester.Texts())
	}
	if !tester.HasText("附近没有发现设备") {
		t.Errorf("the timed-out panel does not say nothing was found; texts = %v", tester.Texts())
	}

	// The refresh control reopens the window on the very next frame, and the
	// window runs out again on its own.
	if err := tester.Click("刷新"); err != nil {
		t.Fatalf("click refresh: %v", err)
	}
	if !hasRole(tester, ui.RoleProgress) {
		t.Fatalf("refresh does not go back to searching; texts = %v", tester.Texts())
	}
	tester.Advance(searchWindow)
	if hasRole(tester, ui.RoleProgress) {
		t.Errorf("the panel still spins after the refreshed window ran out; texts = %v", tester.Texts())
	}
	if !tester.HasText("刷新") {
		t.Errorf("the timed-out panel has no refresh control; texts = %v", tester.Texts())
	}
}

// The search window opens on an empty list, closes while a device is listed,
// and opens again when the list empties; a refresh reopens it. A frame after
// the window has run out stays on the still hint until the user asks again.
func TestSearchWindowState(t *testing.T) {
	s := &HomeViewState{}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	if got := s.searchLeft(0, now); got != searchWindow {
		t.Errorf("first empty frame left = %v, want %v", got, searchWindow)
	}
	if got := s.searchLeft(1, now.Add(time.Second)); got != 0 {
		t.Errorf("frame with a device left = %v, want 0", got)
	}
	if got := s.searchLeft(0, now.Add(2*time.Second)); got != searchWindow {
		t.Errorf("empty frame after a device left = %v, want %v", got, searchWindow)
	}
	if got := s.searchLeft(0, now.Add(2*time.Second+searchWindow)); got != 0 {
		t.Errorf("frame after the window ran out left = %v, want 0", got)
	}
	if got := s.searchLeft(0, now.Add(2*time.Second+searchWindow+time.Minute)); got != 0 {
		t.Errorf("later frame reopened the window by itself: left = %v", got)
	}

	s.refreshDevices()
	if got := s.searchLeft(0, now.Add(2*time.Second+searchWindow+2*time.Minute)); got != searchWindow {
		t.Errorf("frame after refresh left = %v, want %v", got, searchWindow)
	}
}

// The desktop must hand discovery a positive announce interval: with zero,
// discovery announces only in its startup burst and never expires devices.
func TestDesktopHandsDiscoveryAPositiveAnnounceInterval(t *testing.T) {
	if got := desktopAppConfig(desktopConfig{Alias: "This-PC"}).AnnounceInterval; got <= 0 {
		t.Fatalf("desktop announce interval = %v, want positive", got)
	}
}

func TestSelectedFilesRenderNameAndSize(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias: "This-PC",
		selected: []selectedFile{
			{Path: `C:\a\report.pdf`, Name: "report.pdf", Size: 2048},
			{Path: `C:\a\photo.png`, Name: "photo.png", Size: 1 << 20},
		},
	})

	for _, want := range []string{"发送文件", "report.pdf", "2.0 KiB", "photo.png", "1.0 MiB", "2 个文件", "添加文件", "清空"} {
		if !tester.HasText(want) {
			t.Errorf("selected frame is missing %q; texts = %v", want, tester.Texts())
		}
	}
	if tester.HasText("准备发送") {
		t.Error("the empty workbench state still renders with files selected")
	}
}

func TestInvalidFileMarksTheRowUnavailable(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias:    "This-PC",
		selected: []selectedFile{{Path: `C:\a\gone.zip`, Name: "gone.zip", Err: "文件已不存在或不是文件"}},
	})

	texts := strings.Join(tester.Texts(), "\n")
	if !strings.Contains(texts, "文件不可用") {
		t.Errorf("an invalid file does not say it is unavailable; texts = %v", tester.Texts())
	}
}

func TestDropExtendsSelectionWithoutSending(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	for _, path := range []string{a, b} {
		if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &HomeViewState{}
	rows := deviceRows([]app.Device{{Alias: "Phone", Fingerprint: "fp"}}, nil)
	tester := ui.NewTester(func(c *ui.Context) {
		s.renderPage(c, pageModel{
			devices: rows, target: s.snapshotTarget(), selected: s.snapshotSelected(),
			notice: s.takeNotice(), settingsUp: s.settingsOpen,
		})
	}, 1020, 640)
	for range 5 {
		if button, ok := tester.Access("选择设备 Phone"); ok && button.Focused {
			break
		}
		tester.Key(0, ui.KeyTab)
	}
	tester.Key(0, ui.KeyEnter)
	if s.snapshotTarget() != "fp" || !tester.HasText("先选择文件") {
		t.Fatalf("keyboard selection failed: %v", tester.Texts())
	}
	if !tester.DragFiles(700, 320) || !tester.HasText("松开以添加文件") {
		t.Fatal("workbench did not highlight on drag")
	}
	if !tester.DropFiles(700, 320, a, a, dir) || !tester.HasText("已跳过 1 个") {
		t.Fatalf("missing notice for skipped folder: %v", tester.Texts())
	}
	if !tester.DropFiles(700, 320, a, b) {
		t.Fatal("workbench refused the drop")
	}
	if got := s.snapshotSelected(); len(got) != 2 || got[0].Path != a || got[1].Path != b || len(s.snapshotSends()) != 0 {
		t.Fatalf("unexpected selection or transfer after drop: %+v", got)
	}
	for _, want := range []string{"2 个文件", "6 B", "发送给 Phone"} {
		if !tester.HasText(want) {
			t.Errorf("missing %q after drop: %v", want, tester.Texts())
		}
	}
	for _, button := range []string{"关闭提示", "移除文件 a.txt", "设置"} {
		if err := tester.Click(button); err != nil {
			t.Fatal(err)
		}
	}
	if !s.settingsOpen || !tester.HasText("设备别名") {
		t.Fatal("settings did not open")
	}
	tester.DropFiles(940, 300, a)
	if got := s.snapshotSelected(); len(got) != 1 || got[0].Path != b || s.takeNotice() != "" {
		t.Fatalf("drop while editing settings changed selection: %v", got)
	}
}

func TestDeviceRowsRenderAliasAndAddress(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias: "This-PC",
		devices: []deviceRow{
			{key: "fp-1", alias: "Studio-PC", address: "192.168.1.77"},
		},
	})

	for _, want := range []string{"附近设备 (1)", "Studio-PC", "192.168.1.77"} {
		if !tester.HasText(want) {
			t.Errorf("device card is missing %q; texts = %v", want, tester.Texts())
		}
	}
	if tester.HasText("正在搜索附近设备…") {
		t.Error("the searching state renders while a device is listed")
	}
}

// A card states where a click would send, but it is not the send action: the
// word "发送" alone on a card was the click affordance that sent by accident.
func TestDeviceCardDoesNotCarryTheSendAction(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias:   "This-PC",
		devices: []deviceRow{{key: "fp-1", alias: "Studio-PC", address: "192.168.1.77"}},
	})

	texts := tester.Texts()
	if len(texts) == 0 {
		t.Fatal("the frame drew nothing")
	}
	for _, text := range texts {
		if text == "发送" {
			t.Errorf("a bare 发送 label still sits on the device card; texts = %v", texts)
		}
	}
}

// The send button names its destination, so the control itself says where the
// files are going rather than leaving it to the card beside it.
func TestSendButtonNamesTheSelectedTarget(t *testing.T) {
	device := app.Device{Alias: "Studio-PC", Fingerprint: "fp-1"}
	selected := renderPageModel(t, 1180, 760, pageModel{
		alias:    "This-PC",
		target:   "fp-1",
		selected: []selectedFile{{Path: `C:\a\a.pdf`, Name: "a.pdf", Size: 10}},
		devices: []deviceRow{{
			key: "fp-1", alias: "Studio-PC", address: "192.168.1.77", device: &device,
		}},
	})
	if !selected.HasText("发送给 Studio-PC") {
		t.Errorf("the button does not name the target; texts = %v", selected.Texts())
	}
}

// A device that left while selected keeps its name on the button, which then
// says why the send cannot start instead of silently doing nothing.
func TestSendButtonReportsAnOfflineTarget(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias:    "This-PC",
		target:   "fp-gone",
		selected: []selectedFile{{Path: `C:\a\a.pdf`, Name: "a.pdf", Size: 10}},
		devices: []deviceRow{{
			key: "fp-gone", alias: "Gone", address: "地址未知", offline: true,
			send: &sendSnapshot{state: app.SendFailed},
		}},
	})
	if !tester.HasText("Gone 已离线") {
		t.Errorf("the button does not report the offline target; texts = %v", tester.Texts())
	}
}

// With nothing selected the button says what is missing instead of showing a
// disabled button whose label gives no reason.
func TestSendButtonSaysWhatIsMissing(t *testing.T) {
	noTarget := renderPageModel(t, 1180, 760, pageModel{
		alias:   "This-PC",
		devices: []deviceRow{{key: "fp-1", alias: "Studio-PC", address: "192.168.1.77"}},
	})
	if !noTarget.HasText("先选择一个设备") {
		t.Errorf("a listed device without a target does not prompt for one; texts = %v", noTarget.Texts())
	}

	noDevices := renderPageModel(t, 1180, 760, pageModel{alias: "This-PC"})
	if !noDevices.HasText("等待附近设备") {
		t.Errorf("an empty device list does not explain the wait; texts = %v", noDevices.Texts())
	}
}

// targetRow names the selection even when it left, so the button can say why
// it is disabled; sendableRow is what may actually start a transfer, and it
// refuses an offline row, a row with no device, and a key that is not listed.
func TestTargetRowNamesTheSelectionAndSendableRowRefusesIt(t *testing.T) {
	live := app.Device{Alias: "Live", Fingerprint: "fp-live"}
	rows := []deviceRow{
		{key: "fp-live", alias: "Live", address: "192.168.1.5", device: &live},
		{key: "fp-gone", alias: "Gone", address: "地址未知", offline: true},
		{key: "fp-bare", alias: "Bare", address: "192.168.1.9"},
	}

	if got := targetRow(pageModel{devices: rows, target: "fp-live"}); got == nil || got.alias != "Live" {
		t.Errorf("targetRow(live) = %+v, want the live row", got)
	}
	if got := targetRow(pageModel{devices: rows, target: "fp-gone"}); got == nil || got.alias != "Gone" {
		t.Errorf("targetRow(offline) = %+v, want the offline row named", got)
	}
	if got := targetRow(pageModel{devices: rows, target: "fp-absent"}); got != nil {
		t.Errorf("targetRow(absent) = %+v, want nil", got)
	}

	if got := sendableRow(pageModel{devices: rows, target: "fp-live"}); got == nil {
		t.Error("sendableRow(live) = nil, want the live row")
	}
	for _, key := range []string{"fp-gone", "fp-bare", "fp-absent", ""} {
		if got := sendableRow(pageModel{devices: rows, target: key}); got != nil {
			t.Errorf("sendableRow(%q) = %+v, want nil", key, got)
		}
	}
}

func TestSendProgressRendersPercentAndCancel(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias: "This-PC",
		devices: []deviceRow{{
			key:     "fp-1",
			alias:   "Studio-PC",
			address: "192.168.1.77",
			send: &sendSnapshot{
				state: app.SendUploading,
				file:  "movie.mkv",
				bytes: 512,
				total: 1024,
			},
		}},
	})

	for _, want := range []string{"movie.mkv", "50%", "取消"} {
		if !tester.HasText(want) {
			t.Errorf("uploading card is missing %q; texts = %v", want, tester.Texts())
		}
	}
	if tester.HasText("发送完成") {
		t.Error("an uploading card reports the send as complete")
	}
}

func TestOfflineDeviceKeepsItsFailedSend(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias:      "This-PC",
		searchOver: true,
		devices: []deviceRow{{
			key:     "unknown",
			alias:   "已离线设备",
			address: "地址未知",
			offline: true,
			send: &sendSnapshot{
				state: app.SendFailed,
				err:   "目标设备已离线",
			},
		}},
	})

	for _, want := range []string{"附近设备 (0)", "刷新", "等待附近设备", "已离线设备", "地址未知", "离线", "目标设备已离线", "重置"} {
		if !tester.HasText(want) {
			t.Errorf("offline card is missing %q; texts = %v", want, tester.Texts())
		}
	}
}

func TestOfferDialogRendersSenderAndBothAnswers(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias: "This-PC",
		offer: &offerModel{
			id:          "session-1",
			senderAlias: "Android 手机",
			files: []app.ReceiveFile{
				{ID: "f1", Name: "a.zip", Size: 1024},
				{ID: "f2", Name: "b.pdf", Size: 2048},
			},
			total: 3072,
		},
		offerBehind: 1,
	})

	for _, want := range []string{"收到文件请求", "Android 手机", "a.zip", "b.pdf", "3.0 KiB", "接收", "拒绝", "还有 1 个待处理请求"} {
		if !tester.HasText(want) {
			t.Errorf("offer dialog is missing %q; texts = %v", want, tester.Texts())
		}
	}
}

func TestNoticeRendersWithDismissButton(t *testing.T) {
	tester := renderPageModel(t, 1180, 760, pageModel{
		alias:  "This-PC",
		notice: "配置读取失败，已使用默认设置",
	})

	if !tester.HasText("配置读取失败，已使用默认设置") || !tester.HasText("关闭提示") {
		t.Errorf("notice is not drawn; texts = %v", tester.Texts())
	}
}

func TestSettingsDialogOnlyRendersWhenOpen(t *testing.T) {
	closed := renderPageModel(t, 1180, 760, pageModel{alias: "This-PC"})
	if closed.HasText("设备别名") {
		t.Error("the settings dialog renders while closed")
	}

	open := renderPageModel(t, 1180, 760, pageModel{
		alias:      "This-PC",
		settingsUp: true,
	})
	for _, want := range []string{"设置", "设备别名", "接收保存目录", "浏览", "接收批准策略", "每次询问", "关于", "保存"} {
		if !open.HasText(want) {
			t.Errorf("open settings dialog is missing %q; texts = %v", want, open.Texts())
		}
	}
}

func TestDesktopVersion(t *testing.T) {
	for _, tt := range []struct{ injected, packaged, want string }{
		{"", "", "dev"},
		{"", "0.3.0", "v0.3.0"},
		{"", "v0.3.0", "v0.3.0"},
		{"v0.1.0", "0.3.0", "v0.1.0"},
	} {
		if got := desktopVersion(tt.injected, tt.packaged); got != tt.want {
			t.Errorf("desktopVersion(%q, %q) = %q, want %q", tt.injected, tt.packaged, got, tt.want)
		}
	}
}

func TestOfferTakesPriorityAndPreservesSettingsDraft(t *testing.T) {
	home := isolateDesktopConfigEnv(t)
	active := filepath.Join(home, "active")
	application, err := app.NewUI(app.UIConfig{Alias: "This-PC", ReceiveDir: active})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Close() })
	s := &HomeViewState{
		app: application, version: desktopVersion(version, ""), receiveDir: active,
		cfg: desktopConfig{Alias: "saved", ReceiveDir: filepath.Join(home, "next-start")},
	}
	var offer *offerModel
	tester := ui.NewTester(func(c *ui.Context) {
		m := s.pageModel(c.Now())
		m.offer = offer
		s.renderPage(c, m)
	}, 1020, 640)
	if err := tester.Click("设置"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"关于", s.version, "LocalSend v2.2", "Apache-2.0"} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in settings: %v", want, tester.Texts())
		}
	}
	s.settings.alias = "draft"
	offer = &offerModel{id: "incoming", senderAlias: strings.Repeat("手机", 40)}
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	if tester.HasText("设备别名") || !tester.HasText("保存到 "+active) || tester.HasText("next-start") {
		t.Fatalf("expected only the active destination during an offer: %v", tester.Texts())
	}
	for _, name := range []string{"拒绝", "接收"} {
		if answer, ok := tester.Access(name); !ok || answer.Offscreen {
			t.Fatalf("missing answer %q during offer", name)
		}
	}
	offer = nil
	tester.Frame()
	if field, ok := tester.Access("alias"); !ok || field.Value != "draft" {
		t.Fatalf("draft was lost: %q", field.Value)
	}
	tester.Key(0, ui.KeyEscape)
	if s.settingsOpen || tester.HasText("设备别名") || s.cfg.Alias != "saved" {
		t.Fatal("Escape did not discard the draft")
	}
}

// The settings form edits live state: the dialog binds s.settings directly, so
// a value typed into the rendered frame must land on the state the save reads.
func TestSettingsDialogEditsLiveState(t *testing.T) {
	s := &HomeViewState{}
	s.settings = settingsForm{alias: "Old-Name", receiveDir: `C:\Downloads`, approvalIdx: 0}
	tester := ui.NewTester(func(c *ui.Context) {
		s.renderPage(c, pageModel{alias: "This-PC", settingsUp: true})
	}, 1180, 760)
	tester.Frame()

	field, ok := tester.Access("alias")
	if !ok {
		t.Fatalf("the alias field is not in the accessibility tree; texts = %v", tester.Texts())
	}
	if field.Value != "Old-Name" {
		t.Fatalf("the field shows %q, want the current alias", field.Value)
	}
	tester.ClickAt(field.Bounds.X+10, field.Bounds.Y+10)
	tester.Type("-typed")
	if s.settings.alias != "-typedOld-Name" {
		t.Errorf("settings.alias = %q after typing; the dialog is bound to a copy", s.settings.alias)
	}
}

func TestDeviceRowsPutLiveDevicesBeforeOfflineOnes(t *testing.T) {
	devices := []app.Device{{Alias: "Live", Fingerprint: "fp-live"}}
	sends := map[string]sendSnapshot{
		"fp-gone-b": {state: app.SendFailed, alias: "Gone B"},
		"fp-gone-a": {state: app.SendFailed, alias: "Gone A"},
	}

	rows := deviceRows(devices, sends)
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}
	if rows[0].alias != "Live" || rows[0].offline {
		t.Errorf("row 0 = %+v, want the live device", rows[0])
	}
	if rows[1].alias != "Gone A" || rows[2].alias != "Gone B" {
		t.Errorf("offline rows are not sorted: %q then %q", rows[1].alias, rows[2].alias)
	}
}

func TestOfflineRowFallsBackToPlaceholders(t *testing.T) {
	rows := deviceRows(nil, map[string]sendSnapshot{"fp-gone": {state: app.SendFailed}})
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if rows[0].alias != "已离线设备" || rows[0].address != "地址未知" {
		t.Errorf("row = %+v, want placeholder alias and address", rows[0])
	}
}

func TestInitialsTakesOneLetterPerWord(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Studio-PC", "SP"},
		{"Peer Alias", "PA"},
		{"android_phone", "AP"},
		{"localhost", "L"},
		{"", ""},
		{"  spaced  name  ", "SN"},
	}
	for _, c := range cases {
		if got := initials(c.in); got != c.want {
			t.Errorf("initials(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A CJK name is a word per character, so "Android 手机" must not become "A手":
// that mark is neither an abbreviation nor a character.
func TestInitialsKeepsCJKNamesToOneCharacter(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Android 手机", "A"},
		{"手机", "手"},
		{"我的电脑", "我"},
		{"東京のPC", "東"},
		{"안드로이드", "안"},
	}
	for _, c := range cases {
		if got := initials(c.in); got != c.want {
			t.Errorf("initials(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{-1, "0 B"},
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{1 << 20, "1.0 MiB"},
		{1 << 30, "1.0 GiB"},
	}
	for _, c := range cases {
		if got := formatBytes(c.in); got != c.want {
			t.Errorf("formatBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormatRate(t *testing.T) {
	if got := formatRate(0); got != "" {
		t.Errorf("formatRate(0) = %q, want empty", got)
	}
	if got := formatRate(2048); got != "2.0 KiB/s" {
		t.Errorf("formatRate(2048) = %q, want %q", got, "2.0 KiB/s")
	}
}
