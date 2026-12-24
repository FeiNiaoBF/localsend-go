//go:build mygo

package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"localsend-go/internal/app"
)

// view is the frame callback MyGo calls: collect the model, then draw it.
func (s *HomeViewState) view(c *ui.Context) {
	s.renderPage(c, s.pageModel(c.Now()))
}

var appMark = ui.NewBitmap(appIcon())

// renderTopBar names the app and offers settings. Who this device is belongs in
// the status line at the bottom: it is reference, not something to look at
// first, and the corner it used to sit in showed a green dot that never changed.
func (s *HomeViewState) renderTopBar(c *ui.Context, m pageModel) {
	ui.Row(c).FillWidth().Height(topBarH).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, "LocalSend Go").FontSize(typeTitle).Bold()
		ui.Spacer(c).Grow(1)
		if bareButton(c, "⚙", iconButton).Label("设置").Clicked() {
			s.openSettings()
		}
	})
}

// renderStatusLine answers one question: which device the peer sees. The port
// and the approval policy used to share this line, and neither changes anything
// a reader can do here. Nobody edits the port, and the policy only matters when
// an offer arrives, where the dialog now states it. A fact the reader cannot act
// on is noise, and noise is what makes an app feel unfinished.
func (s *HomeViewState) renderStatusLine(c *ui.Context, m pageModel) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(statusLineH).AlignItems(ui.Center).Children(func() {
		ui.Text(c, m.alias).FontSize(typeMeta).TextColor(t.TextMuted).
			SingleLine().Ellipsis("…")
	})
}

func (s *HomeViewState) renderWorkbench(c *ui.Context, m pageModel) {
	panel(c).Grow(workbenchGrow).Basis(0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "发送文件").FontSize(typeTitle).Bold()
			ui.Spacer(c).Grow(1)
			if len(m.selected) > 0 {
				metaTextf(c, "%d 个文件", len(m.selected))
			}
		})
		if len(m.selected) == 0 {
			renderWorkbenchEmpty(c, s.pickFiles)
			return
		}
		renderSelectedFiles(c, m.selected, s.removeFile)
		renderWorkbenchActions(c, s.pickFiles, s.clearFiles)
	})
}

func renderWorkbenchEmpty(c *ui.Context, pick func(bool)) {
	t := c.Theme()
	ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
		ui.Text(c, "准备发送").FontSize(typeTitle).Bold()
		meta(c, "选择一个或多个文件，然后从右侧选择设备。")
		if ui.Button(c, "选择文件").Width(pickButtonW).Height(pickButtonH).FontSize(typeTitle).Bold().
			Radius(radiusCard).Background(t.Accent).TextColor(t.AccentText).Clicked() {
			pick(false)
		}
	})
}

func renderSelectedFiles(c *ui.Context, files []selectedFile, remove func(string)) {
	t := c.Theme()
	ui.Scroll(c).Grow(1).Gap(7).Children(func() {
		for _, file := range files {
			file := file
			ui.Row(c).FillWidth().Padding(rowPadV, rowPadH).Gap(10).AlignItems(ui.Center).
				Radius(radiusCard).Background(t.SurfaceHover).Border(hairline, t.Border).Children(func() {
				nameColor := t.Text
				name := file.Name
				if file.Err != "" {
					nameColor = t.Danger
					name += "，文件不可用"
				}
				ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, name).FontSize(typeBody).Grow(1).Wrap().TextColor(nameColor)
					ui.Text(c, formatBytes(file.Size)).FontSize(typeMeta).TextColor(t.TextMuted)
				})
				if bareButton(c, "×", removeButton).FontSize(typeTitle).Label("移除文件").Clicked() {
					remove(file.Path)
				}
			})
		}
	})
}

func renderWorkbenchActions(c *ui.Context, pick func(bool), clear func()) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		if quietButton(c, "添加文件").Clicked() {
			pick(true)
		}
		ui.Spacer(c).Grow(1)
		if quietButton(c, "清空").Clicked() {
			clear()
		}
	})
}

func (s *HomeViewState) renderDevices(c *ui.Context, m pageModel) {
	panel(c).Grow(devicesGrow).Basis(0).Gap(panelHeaderGap).Children(func() {
		ui.Textf(c, "附近设备 (%d)", len(m.devices)).FontSize(typeTitle).Bold().
			SingleLine().Ellipsis("…")
		switch {
		case len(m.devices) == 0 && !m.searchOver:
			// Wake the page when the search window runs out; until then the
			// spinner keeps repainting itself and no view rebuild is needed.
			if m.searchLeft > 0 {
				c.After(m.searchLeft)
			}
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				ui.Spinner(c)
				meta(c, "正在搜索附近设备…")
			})
		case len(m.devices) == 0:
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				meta(c, "附近没有发现设备")
				if quietButton(c, "刷新").Clicked() {
					s.refreshDevices()
				}
			})
		default:
			ui.Scroll(c).Grow(1).Gap(listGap).Children(func() {
				for _, row := range m.devices {
					row := row
					s.renderDeviceCard(c, row, row.key != "" && row.key == m.target)
				}
			})
		}
		s.renderSendButton(c, m)
	})
}

// renderSendButton draws the page's one filled control. Its label names the
// destination, so the button itself says where the files are going, and it is
// disabled until both a device and a file are ready.
func (s *HomeViewState) renderSendButton(c *ui.Context, m pageModel) {
	target := targetRow(m)
	sendable := sendableRow(m)
	busy := sendable != nil && sendInFlight(sendable.send)
	ready := sendable != nil && len(m.selected) > 0 && !busy

	var label string
	switch {
	case busy:
		label = "正在发送"
	case sendable != nil:
		label = "发送给 " + sendable.alias
	case target != nil:
		label = target.alias + " 已离线"
	case len(m.devices) > 0:
		label = "先选择一个设备"
	default:
		label = "等待附近设备"
	}

	// One button either way. A filled primary that cannot be pressed reads as a
	// live control, so the unavailable state is drawn as the quiet kind.
	if !ready {
		ui.Button(c, label).FillWidth().Height(sendButtonH).Radius(radiusControl).
			Background(c.Theme().Surface).Border(hairline, c.Theme().Border).
			TextColor(c.Theme().TextMuted).Disabled(true)
		return
	}
	if ui.PrimaryButton(c, label).FillWidth().Height(sendButtonH).Radius(radiusControl).Clicked() {
		s.sendTo(*sendable.device)
	}
}

// sendInFlight reports whether a send is running or still being cancelled.
func sendInFlight(send *sendSnapshot) bool {
	if send == nil {
		return false
	}
	switch send.state {
	case app.SendPreparing, app.SendUploading:
		return true
	}
	return send.cancelling
}

// targetRow returns the listed row matching the target, nil when the target is
// unset or no longer listed. A row that went offline still matches: it names
// itself on the button and keeps the button disabled, so the label says why.
func targetRow(m pageModel) *deviceRow {
	for i := range m.devices {
		row := &m.devices[i]
		if row.key != "" && row.key == m.target {
			return row
		}
	}
	return nil
}

// sendableRow returns the target row when it can take a send: listed, online,
// and backed by a device the app can resolve.
func sendableRow(m pageModel) *deviceRow {
	row := targetRow(m)
	if row == nil || row.offline || row.device == nil {
		return nil
	}
	return row
}

// renderDeviceCard draws one device. A click selects it, which is the only
// thing a card does: the transfer starts from the send button below the file
// list, so a click here can never put a file on the wrong machine.
func (s *HomeViewState) renderDeviceCard(c *ui.Context, row deviceRow, selected bool) {
	t := c.Theme()
	cardEl := card(c)
	if selected {
		cardEl = cardEl.BorderColor(t.Accent)
	}
	if row.device != nil {
		key := row.key
		cardEl = cardEl.Cursor(ui.CursorPointer).OnClick(func() { s.selectTarget(key) })
	}
	cardEl.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			// The mark is drawn from the theme rather than ui.Avatar: Avatar
			// hashes the name into a random hue, which fights the one accent.
			ui.Box(c).Width(avatarSize).Height(avatarSize).Radius(radiusPill).
				Background(t.SurfacePressed).Center().Label(row.alias).Children(func() {
				ui.Text(c, initials(row.alias)).FontSize(typeMeta).Bold().TextColor(t.TextMuted)
			})
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, row.alias).FontSize(typeBody).Bold().SingleLine().Ellipsis("…")
				ui.Text(c, row.address).FontSize(typeMeta).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			})
			if row.offline {
				ui.Text(c, "离线").FontSize(typeMeta).TextColor(t.Danger)
			}
		})
		if row.send != nil {
			s.renderSendState(c, row.key, *row.send)
		}
	})
}

func (s *HomeViewState) renderSendState(c *ui.Context, key string, send sendSnapshot) {
	t := c.Theme()
	switch send.state {
	case app.SendPreparing, app.SendUploading:
		file := send.file
		if file == "" {
			file = "准备传输…"
		}
		progress := 0.0
		if send.total > 0 {
			progress = float64(send.bytes) / float64(send.total)
			if progress > 1 {
				progress = 1
			}
		}
		// The card sits inside the device list's scroll viewport, so it holds
		// three lines at most: the file with its percent, the bar, and the
		// actions. Stacked wider, its own cancel button fell below the fold.
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, file).FontSize(typeMeta).TextColor(t.Text).Grow(1).SingleLine().Ellipsis("…")
			metaTextf(c, "%.0f%%", progress*100)
		})
		ui.Progress(c, progress)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if send.rate > 0 {
				meta(c, formatRate(send.rate))
			}
			ui.Spacer(c).Grow(1)
			if send.cancelling {
				ui.Text(c, "正在取消…").FontSize(typeMeta).TextColor(t.Warning)
			} else if quietButton(c, "取消").Clicked() {
				s.cancelSend(key)
			}
		})
	case app.SendCompleted:
		sendResult(c, "发送完成", t.Success, true, s.resetSend, key)
	case app.SendCancelled:
		sendResult(c, "发送已取消", t.Warning, false, s.resetSend, key)
	case app.SendFailed:
		errorText := send.err
		if errorText == "" {
			errorText = "发送失败"
		}
		sendResult(c, errorText, t.Danger, false, s.resetSend, key)
	}
}

// sendResult draws a terminal send state: the outcome, then the only action
// left on it.
func sendResult(c *ui.Context, message string, color ui.Color, bold bool, reset func(string), key string) {
	text := ui.Text(c, message).FontSize(typeMeta).TextColor(color).Wrap()
	if bold {
		text.Bold()
	}
	if quietButton(c, "重置").Clicked() {
		reset(key)
	}
}

func (s *HomeViewState) renderOffer(c *ui.Context, m pageModel) {
	offer := m.offer
	dialog(c, dialogWidth, func() {
		ui.Column(c).Gap(12).Children(func() {
			ui.Text(c, "收到文件请求").FontSize(typeTitle).Bold()
			metaTextf(c, "来自 %s，%d 个文件，%s", offer.senderAlias, len(offer.files), formatBytes(int64(offer.total))).Wrap()
			ui.Scroll(c).MaxHeight(offerListMaxH).Gap(4).Children(func() {
				for _, file := range offer.files {
					ui.Row(c).FillWidth().Children(func() {
						ui.Text(c, file.Name).FontSize(typeMeta).Grow(1).Wrap()
						meta(c, formatBytes(int64(file.Size)))
					})
				}
			})
			if m.offerBehind > 0 {
				metaTextf(c, "还有 %d 个待处理请求", m.offerBehind)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if quietButton(c, "拒绝").Padding(8, 14).Clicked() {
					s.answerOffer(offer.id, false)
				}
				if ui.PrimaryButton(c, "接收").Padding(8, 16).Radius(radiusControl).Clicked() {
					s.answerOffer(offer.id, true)
				}
			})
		})
	})
}

func (s *HomeViewState) renderSettings(c *ui.Context, m pageModel) {
	t := c.Theme()
	dialog(c, settingsWidth, func() {
		ui.Column(c).Gap(pageGap).Children(func() {
			ui.Text(c, "设置").FontSize(typeTitle).Bold()
			meta(c, "保存后需要重启应用才能生效。")
			ui.Field(c, "设备别名", func() {
				ui.TextInput(c, &s.settings.alias).Label("alias").FillWidth()
			})
			ui.Field(c, "接收保存目录", func() {
				ui.TextInput(c, &s.settings.receiveDir).Label("receiveDir").FillWidth()
			})
			ui.Field(c, "接收批准策略", func() {
				ui.Segmented(c, &s.settings.approvalIdx, "每次询问", "自动接收", "拒绝")
			})
			card(c).Children(func() {
				ui.Text(c, "关于").FontSize(typeBody).Bold()
				ui.Row(c).FillWidth().Gap(panelHeaderGap).AlignItems(ui.Center).Children(func() {
					ui.Image(c, appMark).Width(32).Height(32)
					ui.Text(c, "LocalSend Go").Bold()
					meta(c, m.version)
					ui.Spacer(c).Grow(1)
					meta(c, "LocalSend v"+m.protocol)
					meta(c, "Apache-2.0")
				})
			})
			if s.settings.err != "" {
				ui.Text(c, s.settings.err).FontSize(typeMeta).TextColor(t.Danger).Wrap()
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if quietButton(c, "取消").Padding(8, 14).Clicked() {
					s.settingsOpen = false
				}
				if ui.PrimaryButton(c, "保存").Padding(8, 16).Radius(radiusControl).Clicked() {
					s.saveSettings()
				}
			})
		})
	})
}

// dialog styles the shared dialog shell: dimmed backdrop, panel face, content.
func dialog(c *ui.Context, width float32, content func()) {
	t := c.Theme()
	open := true
	ui.DialogBase(c, &open, func(backdrop, panelEl ui.Element) {
		backdrop.Background(dialogScrim(t))
		panelEl.Width(width).MaxWidthPercent(percentLimit).Padding(panelPad+4).Gap(pageGap).
			Radius(radiusPanel).Background(t.Surface).Border(hairline, t.Border)
		content()
	})
}

// initials returns the mark for a device: two leading letters of a Latin name,
// one per word, and the first character of a name that starts with a CJK
// character, which is already a word on its own. Mixing the two rules gives
// marks like "A手" for "Android 手机", which read as neither.
func initials(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	first := []rune(name)[0]
	if unicode.Is(unicode.Han, first) || unicode.Is(unicode.Hiragana, first) ||
		unicode.Is(unicode.Katakana, first) || unicode.Is(unicode.Hangul, first) {
		return string(first)
	}

	var out []rune
	atWord := true
	for _, r := range name {
		if r == ' ' || r == '-' || r == '_' {
			atWord = true
			continue
		}
		if unicode.Is(unicode.Han, r) {
			break
		}
		if atWord {
			out = append(out, unicode.ToUpper(r))
			atWord = false
			if len(out) == 2 {
				break
			}
		}
	}
	return string(out)
}

func deviceIP(device app.Device) string {
	address, ok := device.PrimaryAddress()
	if !ok {
		return "地址未知"
	}
	return address.IP.String()
}

func formatBytes(value int64) string {
	if value < 0 {
		value = 0
	}
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	divisor := int64(unit)
	exponent := 0
	for n := value / unit; n >= unit && exponent < 3; n /= unit {
		divisor *= unit
		exponent++
	}
	return fmt.Sprintf("%.1f %ciB", float64(value)/float64(divisor), "KMGT"[exponent])
}

func formatRate(rate float64) string {
	if rate <= 0 {
		return ""
	}
	return formatBytes(int64(rate)) + "/s"
}
