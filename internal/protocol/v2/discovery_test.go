package v2

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnnouncementJSONFlattensDeviceInfo(t *testing.T) {
	announcement := Announcement{
		DeviceInfo: DeviceInfo{
			Alias:       "Nice Orange",
			Version:     Version,
			DeviceModel: "Samsung",
			DeviceType:  DeviceMobile,
			Fingerprint: "random string",
			Port:        53317,
			Protocol:    ProtocolHTTPS,
			Download:    true,
		},
		Announce: true,
	}

	data, err := json.Marshal(announcement)
	if err != nil {
		t.Fatal(err)
	}
	jsonText := string(data)
	for _, expected := range []string{
		`"alias":"Nice Orange"`,
		`"version":"2.2"`,
		`"deviceModel":"Samsung"`,
		`"deviceType":"mobile"`,
		`"fingerprint":"random string"`,
		`"port":53317`,
		`"protocol":"https"`,
		`"download":true`,
		`"announce":true`,
	} {
		if !strings.Contains(jsonText, expected) {
			t.Errorf("announcement JSON %s does not contain %s", jsonText, expected)
		}
	}

	var decoded Announcement
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != announcement {
		t.Errorf("round trip mismatch:\n got %#v\nwant %#v", decoded, announcement)
	}
}

func TestDecodeAnnouncementOfficialExample(t *testing.T) {
	data := []byte(`{
		"alias": "Secret Banana",
		"version": "2.0",
		"deviceModel": "Windows",
		"deviceType": "desktop",
		"fingerprint": "random string",
		"port": 53317,
		"protocol": "https",
		"download": true,
		"announce": true
	}`)

	announcement, err := DecodeAnnouncement(data)
	if err != nil {
		t.Fatal(err)
	}
	if announcement.Alias != "Secret Banana" || announcement.Version != "2.0" {
		t.Errorf("unexpected identity: %#v", announcement.DeviceInfo)
	}
	if announcement.DeviceType != DeviceDesktop {
		t.Errorf("deviceType = %q, want desktop", announcement.DeviceType)
	}
	if !announcement.Download || !announcement.Announce {
		t.Errorf("flags not preserved: %#v", announcement)
	}
}

func TestDecodeAnnouncementUnknownDeviceTypeFallsBackToDesktop(t *testing.T) {
	data := []byte(`{
		"alias": "Fridge",
		"version": "2.2",
		"deviceType": "fridge",
		"fingerprint": "abc",
		"port": 53317,
		"protocol": "http",
		"announce": true
	}`)

	announcement, err := DecodeAnnouncement(data)
	if err != nil {
		t.Fatal(err)
	}
	if announcement.DeviceType != DeviceDesktop {
		t.Errorf("deviceType = %q, want desktop", announcement.DeviceType)
	}
}

func TestDecodeAnnouncementRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		json string
	}{
		{"empty", `{}`},
		{"empty alias", `{"alias":"","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`},
		{"control alias", `{"alias":"a\nb","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`},
		{"zero port", `{"alias":"a","version":"2.2","fingerprint":"fp","port":0,"protocol":"http"}`},
		{"bad protocol", `{"alias":"a","version":"2.2","fingerprint":"fp","port":53317,"protocol":"ftp"}`},
		{"missing fingerprint", `{"alias":"a","version":"2.2","port":53317,"protocol":"http"}`},
		{"trailing data", `{"alias":"a","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"} garbage`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := DecodeAnnouncement([]byte(test.json)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestDecodeRegisterResponseWithoutPortOrProtocol(t *testing.T) {
	data := []byte(`{
		"alias": "Nice Orange",
		"version": "2.0",
		"deviceModel": "Samsung",
		"deviceType": "mobile",
		"fingerprint": "random string",
		"download": true
	}`)
	response, err := DecodeRegisterResponse(data)
	if err != nil {
		t.Fatal(err)
	}
	if response.Alias != "Nice Orange" || response.Fingerprint != "random string" || !response.Download {
		t.Errorf("unexpected response: %#v", response)
	}
}

func TestDecodeRegisterResponseAllowsMissingFingerprint(t *testing.T) {
	// HTTPS callers identify the peer by its certificate, and the official
	// DTO defaults the response fingerprint to empty.
	data := []byte(`{"alias":"peer","version":"2.2"}`)
	response, err := DecodeRegisterResponse(data)
	if err != nil {
		t.Fatal(err)
	}
	if response.Fingerprint != "" {
		t.Errorf("fingerprint = %q, want empty", response.Fingerprint)
	}
}

func TestDecodeRegisterNormalizesProtocolCase(t *testing.T) {
	data := []byte(`{"alias":"a","version":"2.2","fingerprint":"fp","port":53317,"protocol":"HTTPS"}`)
	info, err := DecodeRegister(data)
	if err != nil {
		t.Fatal(err)
	}
	if info.Protocol != ProtocolHTTPS {
		t.Errorf("protocol = %q, want normalized https", info.Protocol)
	}
}
