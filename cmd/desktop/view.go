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

// MyGo tints these paths with the text color of their container.
func lineIcon(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="` + path + `"/></svg>`))
}

var (
	appMark    = ui.NewBitmap(appIcon())
	folderIcon = lineIcon("M2 8V6Q2 4 4 4H9L12 7H20Q22 7 22 9V18Q22 20 20 20H4Q2 20 2 18Z M8.5 14L12 10.5L15.5 14 M12 11V17")
	nearbyIcon = lineIcon("M12 16H4Q2 16 2 14V6Q2 4 4 4H17Q19 4 19 6V7 M9 16V20 M5 20H12 M15 11Q15 10 16 10H21Q22 10 22 11V20Q22 21 21 21H16Q15 21 15 20Z M18 18.5H19")
	fileIcon   = lineIcon("M13 3H6Q4 3 4 5V19Q4 21 6 21H18Q20 21 20 19V10Z M13 3V10H20 M8 14H16 M8 17H13")
	checkIcon  = lineIcon("M4 12L9.5 17.5L20 6.5")
)

func (s *HomeViewState) renderTopBar(c *ui.Context, m pageModel) {
	ui.Row(c).FillWidth().Height(topBarH).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Image(c, appMark).Width(32).Height(32)
		ui.Text(c, "LocalSend Go").FontSize(typeTitle).Bold()
		ui.Spacer(c).Grow(1)
		meta(c, m.alias).MaxWidthPercent(50).SingleLine().Ellipsis("…").Tooltip(m.alias)
		if quietButton(c, "设置").Height(iconButton).Padding(0, 16).Clicked() {
			s.openSettings()
		}
	})
}

func (s *HomeViewState) renderWorkbench(c *ui.Context, m pageModel) {
	t := c.Theme()
	area := panel(c).Grow(1).Basis(0)
	dragging := false
	if !m.settingsUp && m.offer == nil {
		dragging = area.FileDragOver()
		if paths := area.DroppedFiles(); len(paths) > 0 {
			s.addFiles(paths)
		}
	}
	if dragging {
		area.BorderColor(t.Accent).Background(t.Surface.Mix(t.Accent, 0.10))
	}
	area.Children(func() {
		ui.Row(c).FillWidth().Height(removeButton).AlignItems(ui.Center).Gap(cardGap).Children(func() {
			ui.Text(c, "发送文件").FontSize(typeTitle).Bold()
			ui.Spacer(c).Grow(1)
			if dragging {
				meta(c, "松开以添加文件")
			} else if len(m.selected) > 0 {
				var total int64
				for _, file := range m.selected {
					total += file.Size
				}
				metaTextf(c, "%d 个文件", len(m.selected))
				meta(c, formatBytes(total))
			}
		})
		if len(m.selected) == 0 {
			s.renderWorkbenchEmpty(c)
		} else {
			renderSelectedFiles(c, m.selected, s.removeFile)
		}
		ui.Row(c).FillWidth().Gap(cardGap).AlignItems(ui.Center).Children(func() {
			if len(m.selected) > 0 {
				if quietButton(c, "添加文件").Height(sendButtonH).Clicked() {
					s.pickFiles()
				}
				if quietButton(c, "清空").Height(sendButtonH).Clicked() {
					s.clearFiles()
				}
			}
			ui.Spacer(c).Grow(1)
			s.renderSendButton(c, m)
		})
	})
}

func (s *HomeViewState) renderWorkbenchEmpty(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Grow(1).Center().Gap(panelHeaderGap).Radius(radiusCard).Background(t.SurfaceHover).Children(func() {
		ui.Icon(c, folderIcon).Width(48).Height(48).TextColor(t.Text.Mix(t.Accent, 0.55))
		ui.Text(c, "准备发送").FontSize(typeTitle).Bold()
		meta(c, "拖放文件到这里，或从电脑中选择文件")
		if ui.PrimaryButton(c, "选择文件").Width(pickButtonW).Height(pickButtonH).Radius(radiusControl).Clicked() {
			s.pickFiles()
		}
	})
}

func renderSelectedFiles(c *ui.Context, files []selectedFile, remove func(string)) {
	t := c.Theme()
	ui.Scroll(c).Grow(1).Children(func() {
		for i, file := range files {
			if i > 0 {
				ui.Divider(c).Background(t.Surface.Mix(t.Border, 0.65))
			}
			ui.Row(c.Key(file.Path)).FillWidth().Padding(rowPadV, rowPadH).Gap(12).AlignItems(ui.Center).Children(func() {
				color := t.Text
				name := file.Name
				if file.Err != "" {
					color = t.Danger
					name += "，文件不可用"
				}
				ui.Icon(c, fileIcon).Width(20).Height(20).TextColor(t.TextMuted)
				ui.Text(c, name).FontSize(typeBody).Grow(1).Basis(0).SingleLine().Ellipsis("…").TextColor(color).Tooltip(file.Path)
				meta(c, formatBytes(file.Size))
				if bareButton(c, "×", removeButton).FontSize(typeTitle).Label("移除文件 " + file.Name).Tooltip("移除文件").Clicked() {
					remove(file.Path)
				}
			})
		}
	})
}

func (s *HomeViewState) renderDevices(c *ui.Context, m pageModel) {
	online := m.onlineCount()
	panel(c).Width(devicesWidth).Shrink(0).Gap(panelHeaderGap).Children(func() {
		ui.Row(c).FillWidth().Height(removeButton).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "附近设备 (%d)", online).FontSize(typeTitle).Bold()
			ui.Spacer(c).Grow(1)
			if online > 0 && quietButton(c, "刷新").Clicked() {
				s.refreshDevices()
			}
		})
		if online == 0 {
			empty := ui.Column(c).Center().Gap(10)
			if len(m.devices) == 0 {
				empty.Grow(1)
			}
			empty.Children(func() {
				if !m.searchOver {
					if m.searchLeft > 0 {
						c.After(m.searchLeft)
					}
					ui.Spinner(c)
					meta(c, "正在搜索附近设备…")
					return
				}
				ui.Icon(c, nearbyIcon).Width(40).Height(40).TextColor(c.Theme().TextMuted)
				meta(c, "附近没有发现设备")
				if quietButton(c, "刷新").Clicked() {
					s.refreshDevices()
				}
			})
		}
		if len(m.devices) > 0 {
			ui.Scroll(c).Grow(1).Gap(listGap).Children(func() {
				for _, row := range m.devices {
					s.renderDeviceCard(c, row, row.key != "" && row.key == m.target)
				}
			})
		}
	})
}

// The button names the destination or explains what is still missing.
func (s *HomeViewState) renderSendButton(c *ui.Context, m pageModel) {
	target := targetRow(m)
	sendable := sendableRow(m)
	busy := sendable != nil && sendInFlight(sendable.send)
	ready := sendable != nil && len(m.selected) > 0 && !busy

	var label string
	switch {
	case busy:
		label = "正在发送"
	case sendable != nil && len(m.selected) == 0:
		label = "先选择文件"
	case sendable != nil:
		label = "发送给 " + sendable.alias
	case target != nil:
		label = target.alias + " 已离线"
	case m.onlineCount() > 0:
		label = "先选择一个设备"
	default:
		label = "等待附近设备"
	}

	var button ui.Element
	if ready {
		button = ui.PrimaryButton(c, "")
	} else {
		t := c.Theme()
		button = quietButton(c, "").Background(t.SurfaceHover).TextColor(t.TextMuted).Disabled(true).DimDisabled(false)
	}
	button.Width(sendButtonW).Height(sendButtonH).Radius(radiusControl).Label(label).Tooltip(label).Children(func() {
		ui.Text(c, label).SingleLine().Ellipsis("…")
	})
	if ready && button.Clicked() {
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
	cardEl := card(c.Key(row.key)).Padding(0).Gap(0)
	bg, fg := t.SurfacePressed, t.TextMuted
	if selected {
		cardEl.BorderColor(t.Accent).Background(t.Surface.Mix(t.Accent, 0.10))
		bg, fg = t.Accent, t.AccentText
	} else if row.device != nil && cardEl.Hovered() {
		cardEl.Background(t.SurfacePressed)
	}
	cardEl.Children(func() {
		// Keep transfer actions outside the focusable device button.
		header := ui.Row(c).FillWidth().Padding(cardPad).Gap(10).AlignItems(ui.Center)
		if row.device != nil && !row.offline {
			header.Focusable().Role(ui.RoleButton).Label("选择设备 " + row.alias).
				Cursor(ui.CursorPointer).OnClick(func() { s.selectTarget(row.key) })
		}
		header.Children(func() {
			ui.Box(c).Width(avatarSize).Height(avatarSize).Radius(radiusPill).
				Background(bg).Center().Children(func() {
				ui.Text(c, initials(row.alias)).FontSize(typeMeta).Bold().TextColor(fg)
			})
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, row.alias).FontSize(typeBody).Bold().SingleLine().Ellipsis("…").Tooltip(row.alias)
				ui.Text(c, row.address).FontSize(typeMeta).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			})
			if row.offline {
				ui.Text(c, "离线").FontSize(typeMeta).TextColor(t.Danger)
			} else if selected {
				ui.Icon(c, checkIcon).Width(20).Height(20).TextColor(t.Text.Mix(t.Accent, 0.5)).Label("已选中")
			}
		})
		if row.send != nil {
			ui.Column(c).Padding(0, cardPad, cardPad, cardPad).Gap(cardGap).Children(func() {
				s.renderSendState(c, row.key, *row.send)
			})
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
	// Only the two explicit answers resolve the offer.
	dialog(c.Key("offer-"+offer.id), dialogWidth, func() {
		ui.Column(c).Gap(12).Children(func() {
			ui.Text(c, "收到文件请求").FontSize(typeTitle).Bold()
			ui.Row(c).FillWidth().Gap(cardGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "来自 "+offer.senderAlias).Grow(1).Basis(0).SingleLine().Ellipsis("…").Tooltip(offer.senderAlias)
				metaTextf(c, "%d 个文件，%s", len(offer.files), formatBytes(int64(offer.total)))
			})
			ui.Scroll(c).MaxHeight(offerListMaxH).Gap(4).Children(func() {
				for _, file := range offer.files {
					ui.Row(c).FillWidth().Gap(cardGap).Children(func() {
						ui.Text(c, file.Name).FontSize(typeBody).Grow(1).Basis(0).Wrap()
						meta(c, formatBytes(int64(file.Size)))
					})
				}
			})
			meta(c, "保存到 "+m.receiveDir).SingleLine().Ellipsis("…").Tooltip(m.receiveDir)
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
	dismissed := dialog(c.Key("settings"), settingsWidth, func() {
		ui.Column(c).Gap(pageGap).Children(func() {
			ui.Text(c, "设置").FontSize(typeTitle).Bold()
			meta(c, "保存后，请从系统托盘退出并重新打开应用。")
			ui.Field(c, "设备别名", func() {
				ui.TextInput(c, &s.settings.alias).Label("alias").FillWidth()
			})
			ui.Field(c, "接收保存目录", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(cardGap).Children(func() {
					ui.TextInput(c, &s.settings.receiveDir).Label("receiveDir").Grow(1).Basis(0)
					if quietButton(c, "浏览").Clicked() {
						s.pickReceiveDir()
					}
				})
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
				ui.Text(c, s.settings.err).FontSize(typeMeta).TextColor(t.Danger).SingleLine().Ellipsis("…").Tooltip(s.settings.err)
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
	if dismissed {
		s.settingsOpen = false
	}
}

// dialog returns true when the user presses Escape or clicks the backdrop.
func dialog(c *ui.Context, width float32, content func()) bool {
	t := c.Theme()
	open := true
	ui.DialogBase(c, &open, func(backdrop, panelEl ui.Element) {
		backdrop.Background(dialogScrim(t))
		panelEl.Width(width).MaxWidthPercent(percentLimit).Padding(panelPad+4).Gap(pageGap).
			Radius(radiusPanel).Background(t.Surface).Border(hairline, t.Border)
		content()
	})
	return !open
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
