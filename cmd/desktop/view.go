//go:build mygo

package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"localsend-go/internal/app"
)

const (
	panelRadius = 18
	cardRadius  = 12
)

func desktopTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = ui.Hex("#08121b")
	t.Surface = ui.Hex("#0f1d29")
	t.SurfaceHover = ui.Hex("#142737")
	t.SurfacePressed = ui.Hex("#183044")
	t.Border = ui.Hex("#29475a")
	t.Text = ui.Hex("#e2f4ff")
	t.TextMuted = ui.Hex("#83a2b4")
	t.Accent = ui.Hex("#76dcff")
	t.AccentHover = ui.Hex("#9ae8ff")
	t.AccentPressed = ui.Hex("#4fc8ee")
	t.AccentText = ui.Hex("#06131b")
	t.Danger = ui.Hex("#ff8296")
	t.Warning = ui.Hex("#ffd18a")
	t.Success = ui.Hex("#77e6ae")
	t.Selection = t.Accent.Alpha(0.28)
	t.Focus = t.Accent
	t.Scrollbar = ui.Hex("#345a70")
	t.Radius = 10
	t.Spacing = 4
	t.FontSize = 13
	return t
}

func (s *HomeViewState) view(c *ui.Context) {
	c.SetTheme(desktopTheme())
	t := c.Theme()
	selected := s.snapshotSelected()
	sends := s.snapshotSends()
	notice := s.takeNotice()
	devices := s.app.Devices()
	sessions := s.app.Sessions()

	ui.Column(c).Fill().Background(t.Background).Padding(22).Gap(14).Children(func() {
		s.topBar(c, t)
		if notice != "" {
			ui.Text(c, notice).FontSize(12).TextColor(t.Warning).Wrap()
		}
		ui.Row(c).Grow(1).Gap(18).AlignItems(ui.Stretch).Children(func() {
			s.workbench(c, t, selected)
			s.deviceColumn(c, t, devices, sends)
		})
	})

	if offer := firstPendingOffer(sessions); offer != nil {
		s.offerDialog(c, t, offer, pendingOfferCount(sessions))
	}
	if s.settingsOpen {
		s.settingsDialog(c, t)
	}
}

func (s *HomeViewState) topBar(c *ui.Context, t *ui.Theme) {
	ui.Row(c).FillWidth().Height(48).AlignItems(ui.Center).Children(func() {
		ui.Spacer(c).Grow(1)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(8, 13).Radius(999).
			Background(t.Surface).Border(1, t.Border).Children(func() {
			ui.Box(c).Width(8).Height(8).Radius(4).Background(t.Success).Label("在线")
			ui.Text(c, s.currentAlias()).FontSize(13).Bold()
		})
		if ui.Button(c, "⚙").Width(36).Height(36).Padding(0).Label("设置").Clicked() {
			s.openSettings()
		}
	})
}

func (s *HomeViewState) workbench(c *ui.Context, t *ui.Theme, selected []selectedFile) {
	ui.Column(c).Grow(64).Basis(0).Padding(20).Gap(14).Radius(panelRadius).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "发送文件").FontSize(15).Bold()
			ui.Spacer(c).Grow(1)
			if len(selected) > 0 {
				ui.Textf(c, "%d 个文件", len(selected)).FontSize(12).TextColor(t.TextMuted)
			}
		})
		if len(selected) == 0 {
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				ui.Text(c, "准备发送").FontSize(22).Bold()
				ui.Text(c, "选择一个或多个文件，然后从右侧选择设备。").FontSize(12).TextColor(t.TextMuted)
				if ui.Button(c, "选择文件").Width(220).Height(54).FontSize(16).Bold().
					Radius(12).Background(t.Accent).TextColor(t.AccentText).Clicked() {
					go s.pickFiles(false)
				}
			})
			return
		}

		ui.Scroll(c).Grow(1).Gap(7).Children(func() {
			for _, file := range selected {
				file := file
				ui.Row(c).FillWidth().Padding(10, 12).Gap(10).AlignItems(ui.Center).
					Radius(cardRadius).Background(t.SurfaceHover).Border(1, t.Border).Children(func() {
					ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, file.Name).FontSize(13).Bold().Grow(1).Wrap()
						ui.Text(c, formatBytes(file.Size)).FontSize(11).TextColor(t.TextMuted)
					})
					if ui.Button(c, "×").Width(28).Height(28).Padding(0).FontSize(15).
						Background(t.Surface).Border(1, t.Border).Label("移除文件").Clicked() {
						s.removeFile(file.Path)
					}
				})
			}
		})
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "+ 添加文件").Padding(8, 12).Radius(8).Background(t.Accent).
				TextColor(t.AccentText).Bold().Clicked() {
				go s.pickFiles(true)
			}
			ui.Spacer(c).Grow(1)
			if ui.Button(c, "清空").Padding(8, 12).Radius(8).Background(t.SurfaceHover).
				TextColor(t.TextMuted).Border(1, t.Border).Clicked() {
				s.clearFiles()
			}
		})
	})
}

func (s *HomeViewState) deviceColumn(c *ui.Context, t *ui.Theme, devices []app.Device, sends map[string]sendSnapshot) {
	ui.Column(c).Grow(36).Basis(0).Padding(18).Gap(12).Radius(panelRadius).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "附近设备 (%d)", len(devices)).FontSize(15).Bold()
			ui.Spacer(c).Grow(1)
			ui.Text(c, "局域网").FontSize(11).TextColor(t.TextMuted)
		})
		if len(devices) == 0 {
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在搜索附近设备…").FontSize(12).TextColor(t.TextMuted)
			})
			return
		}
		ui.Scroll(c).Grow(1).Gap(9).Children(func() {
			for _, device := range devices {
				device := device
				fingerprint := device.Fingerprint
				send, hasSend := sends[fingerprint]
				if hasSend {
					s.deviceCard(c, t, device, &send)
				} else {
					s.deviceCard(c, t, device, nil)
				}
			}
		})
	})
}

func (s *HomeViewState) deviceCard(c *ui.Context, t *ui.Theme, device app.Device, send *sendSnapshot) {
	card := ui.Column(c).FillWidth().Padding(13).Gap(8).Radius(cardRadius).
		Background(t.SurfaceHover).Border(1, t.Border)
	if send == nil {
		card = card.Cursor(ui.CursorPointer).OnClick(func() {
			go s.startSend(device)
		})
	}
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Avatar(c, device.Alias, nil)
			ui.Row(c).Grow(1).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, device.Alias).FontSize(13).Bold()
				ui.Text(c, deviceIP(device)).FontSize(11).TextColor(t.TextMuted)
			})
			if send == nil {
				ui.Text(c, "发送").FontSize(12).TextColor(t.Accent).Bold()
			}
		})
		if send == nil {
			return
		}

		switch send.state {
		case app.SendPreparing, app.SendUploading:
			file := send.file
			if file == "" {
				file = "准备传输…"
			}
			ui.Text(c, file).FontSize(12).TextColor(t.Text).Wrap()
			progress := 0.0
			if send.total > 0 {
				progress = float64(send.bytes) / float64(send.total)
				if progress > 1 {
					progress = 1
				}
			}
			ui.Progress(c, progress)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "%.0f%%", progress*100).FontSize(11).TextColor(t.TextMuted)
				ui.Spacer(c).Grow(1)
				if send.rate > 0 {
					ui.Text(c, formatRate(send.rate)).FontSize(11).TextColor(t.TextMuted)
				}
			})
			if send.cancelling {
				ui.Text(c, "正在取消…").FontSize(11).TextColor(t.Warning)
			} else {
				if ui.Button(c, "取消").Padding(6, 10).Radius(7).Background(t.Surface).
					Border(1, t.Border).TextColor(t.TextMuted).Clicked() {
					go s.cancelSend(device.Fingerprint)
				}
			}
		case app.SendCompleted:
			ui.Text(c, "发送完成").FontSize(12).TextColor(t.Success).Bold()
			if ui.Button(c, "重置").Padding(6, 10).Radius(7).Background(t.Surface).
				Border(1, t.Border).TextColor(t.TextMuted).Clicked() {
				s.resetSend(device.Fingerprint)
			}
		case app.SendCancelled:
			ui.Text(c, "发送已取消").FontSize(12).TextColor(t.Warning).Wrap()
			if ui.Button(c, "重置").Padding(6, 10).Radius(7).Background(t.Surface).
				Border(1, t.Border).TextColor(t.TextMuted).Clicked() {
				s.resetSend(device.Fingerprint)
			}
		case app.SendFailed:
			errorText := send.err
			if errorText == "" {
				errorText = "发送失败"
			}
			ui.Text(c, errorText).FontSize(11).TextColor(t.Danger).Wrap()
			if ui.Button(c, "重置").Padding(6, 10).Radius(7).Background(t.Surface).
				Border(1, t.Border).TextColor(t.TextMuted).Clicked() {
				s.resetSend(device.Fingerprint)
			}
		}
	})
}

func (s *HomeViewState) offerDialog(c *ui.Context, t *ui.Theme, offer *app.ReceiveSession, pendingCount int) {
	open := true
	var total uint64
	for _, file := range offer.Files {
		total += file.Size
	}
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(2, 7, 12, 0.74))
		panel.Width(500).MaxWidthPercent(92).Padding(24).Gap(14).Radius(20).
			Background(t.Surface).Border(1, t.Border)
		ui.Column(c).Gap(12).Children(func() {
			ui.Text(c, "收到文件请求").FontSize(21).Bold()
			ui.Textf(c, "来自 %s · %d 个文件 · %s", offer.SenderAlias, len(offer.Files), formatBytes(int64(total))).
				FontSize(12).TextColor(t.TextMuted).Wrap()
			ui.Scroll(c).MaxHeight(170).Gap(4).Children(func() {
				for _, file := range offer.Files {
					ui.Row(c).FillWidth().Children(func() {
						ui.Text(c, file.Name).FontSize(12).Grow(1).Wrap()
						ui.Text(c, formatBytes(int64(file.Size))).FontSize(11).TextColor(t.TextMuted)
					})
				}
			})
			if pendingCount > 1 {
				ui.Textf(c, "还有 %d 个待处理请求", pendingCount-1).FontSize(11).TextColor(t.TextMuted)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "拒绝").Padding(8, 14).Radius(8).Background(t.SurfaceHover).
					Border(1, t.Border).TextColor(t.TextMuted).Clicked() {
					go s.answerOffer(offer.ID, false)
				}
				if ui.PrimaryButton(c, "接收").Padding(8, 16).Radius(8).Clicked() {
					go s.answerOffer(offer.ID, true)
				}
			})
		})
	})
}

func (s *HomeViewState) settingsDialog(c *ui.Context, t *ui.Theme) {
	ui.DialogBase(c, &s.settingsOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(2, 7, 12, 0.74))
		panel.Width(560).MaxWidthPercent(92).Padding(24).Gap(14).Radius(20).
			Background(t.Surface).Border(1, t.Border)
		ui.Column(c).Gap(14).Children(func() {
			ui.Text(c, "设置").FontSize(21).Bold()
			ui.Text(c, "保存后需要重启应用才能生效。").FontSize(12).TextColor(t.TextMuted)
			ui.Field(c, "设备别名", func() {
				ui.TextInput(c, &s.settings.alias).FillWidth()
			})
			ui.Field(c, "接收保存目录", func() {
				ui.TextInput(c, &s.settings.receiveDir).FillWidth()
			})
			ui.Field(c, "接收批准策略", func() {
				ui.Segmented(c, &s.settings.approvalIdx, "每次询问", "自动接收", "拒绝")
			})
			if s.settings.err != "" {
				ui.Text(c, s.settings.err).FontSize(11).TextColor(t.Danger).Wrap()
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Padding(8, 14).Radius(8).Background(t.SurfaceHover).
					Border(1, t.Border).TextColor(t.TextMuted).Clicked() {
					s.settingsOpen = false
				}
				if ui.PrimaryButton(c, "保存").Padding(8, 16).Radius(8).Clicked() {
					s.saveSettings()
				}
			})
		})
	})
}

func firstPendingOffer(sessions []app.ReceiveSession) *app.ReceiveSession {
	for i := range sessions {
		if sessions[i].State == app.ReceiveOffered {
			return &sessions[i]
		}
	}
	return nil
}

func pendingOfferCount(sessions []app.ReceiveSession) int {
	count := 0
	for _, session := range sessions {
		if session.State == app.ReceiveOffered {
			count++
		}
	}
	return count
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
