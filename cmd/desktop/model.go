//go:build mygo

package main

import (
	"sort"
	"time"

	"github.com/egoist/mygo/ui"
	"localsend-go/internal/app"
)

// pageModel is everything one frame draws, collected once per build. Rendering
// reads it and never the app or the mutex, so the page can be built from a
// hand-written model in a test.
type pageModel struct {
	alias      string
	version    string
	protocol   string
	receiveDir string
	notice     string
	selected   []selectedFile
	devices    []deviceRow
	// target is the deviceSendKey the send button acts on, "" when none.
	target string
	offer  *offerModel
	// offerBehind counts offers still waiting behind the one on screen.
	offerBehind int
	settingsUp  bool
	// searchOver says the empty panel's search window has run out, so it
	// shows the still hint and the refresh control instead of the spinner.
	// searchLeft is how much of that window is left, for the frame the
	// panel asks for when it runs out.
	searchOver bool
	searchLeft time.Duration
}

// deviceRow is one card in the device column: a discovered device, or a device
// that left while a send was still tracking it. device is nil for the latter.
type deviceRow struct {
	key     string
	alias   string
	address string
	offline bool
	device  *app.Device
	send    *sendSnapshot
}

// offerModel is the pending receive request shown in the dialog.
type offerModel struct {
	id          string
	senderAlias string
	files       []app.ReceiveFile
	total       uint64
}

// pageModel collects the frame's data and applies the state reconciliation
// that used to live inside the view. now is the frame's clock, which the
// empty panel's search window is measured against.
func (s *HomeViewState) pageModel(now time.Time) pageModel {
	devices := s.app.Devices()
	sessions := s.app.Sessions()
	s.reconcileDevices(devices)
	pending := pendingOffers(sessions)
	s.observeOffers(pending)

	info := s.app.Info()
	rows := deviceRows(devices, s.snapshotSends())
	model := pageModel{
		alias:      info.Alias,
		version:    s.version,
		protocol:   info.Version,
		receiveDir: s.receiveDir,
		notice:     s.takeNotice(),
		selected:   s.snapshotSelected(),
		devices:    rows,
		target:     s.snapshotTarget(),
		settingsUp: s.snapshotSettingsOpen(),
	}
	model.searchLeft = s.searchLeft(len(devices), now)
	model.searchOver = len(devices) == 0 && model.searchLeft <= 0
	if len(pending) > 0 {
		model.offer = offerOf(pending[0])
		model.offerBehind = len(pending) - 1
	}
	return model
}

// A retained transfer to an offline device does not count as a live peer.
func (m pageModel) onlineCount() int {
	count := 0
	for _, row := range m.devices {
		if !row.offline {
			count++
		}
	}
	return count
}

// deviceRows lists live devices first and then the devices that went offline
// while tracked, each group ordered so the frame is stable between builds.
func deviceRows(devices []app.Device, sends map[string]sendSnapshot) []deviceRow {
	present := make(map[string]struct{}, len(devices))
	rows := make([]deviceRow, 0, len(devices)+len(sends))
	for _, device := range devices {
		key := deviceSendKey(device)
		if key != "" {
			present[key] = struct{}{}
		}
		row := deviceRow{key: key, alias: device.Alias, address: deviceIP(device), device: &device}
		if send, ok := sends[key]; ok {
			sendCopy := send
			row.send = &sendCopy
		}
		rows = append(rows, row)
	}

	offlineKeys := make([]string, 0, len(sends))
	for key := range sends {
		if _, ok := present[key]; !ok {
			offlineKeys = append(offlineKeys, key)
		}
	}
	sort.Strings(offlineKeys)
	for _, key := range offlineKeys {
		send := sends[key]
		alias := send.alias
		if alias == "" {
			alias = "已离线设备"
		}
		address := send.address
		if address == "" {
			address = "地址未知"
		}
		rows = append(rows, deviceRow{key: key, alias: alias, address: address, offline: true, send: &send})
	}
	return rows
}

func offerOf(session app.ReceiveSession) *offerModel {
	offer := &offerModel{
		id:          session.ID,
		senderAlias: session.SenderAlias,
		files:       session.Files,
	}
	for _, file := range session.Files {
		offer.total += file.Size
	}
	return offer
}

func pendingOffers(sessions []app.ReceiveSession) []app.ReceiveSession {
	offers := make([]app.ReceiveSession, 0)
	for _, session := range sessions {
		if session.State == app.ReceiveOffered {
			offers = append(offers, session)
		}
	}
	return offers
}

// renderPage draws one frame of the home page.
func (s *HomeViewState) renderPage(c *ui.Context, m pageModel) {
	c.SetTheme(desktopTheme(c.Theme().Dark, c.Preferences()))
	t := c.Theme()

	ui.Column(c).Fill().Background(t.Background).Padding(pagePad).Gap(pageGap).Children(func() {
		s.renderTopBar(c, m)
		if m.notice != "" {
			ui.Row(c).FillWidth().Gap(cardGap).AlignItems(ui.Center).Padding(4, 10).
				Background(t.Surface).Border(hairline, t.Border).Radius(radiusCard).Children(func() {
				ui.Text(c, m.notice).Grow(1).Basis(0).FontSize(typeMeta).SingleLine().Ellipsis("…").Tooltip(m.notice)
				if bareButton(c, "×", removeButton).Label("关闭提示").Clicked() {
					s.setNotice("")
				}
			})
		}
		ui.Row(c).Grow(1).Gap(panelGap).AlignItems(ui.Stretch).Children(func() {
			s.renderDevices(c, m)
			s.renderWorkbench(c, m)
		})
	})

	// Offers expire. Keep the settings draft, but only show one modal at a time.
	if m.offer != nil {
		s.renderOffer(c, m)
	} else if m.settingsUp {
		s.renderSettings(c, m)
	}
}
