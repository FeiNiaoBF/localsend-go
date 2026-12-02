package v2

import (
	"encoding/json"
	"strings"
	"testing"
)

const officialAnnouncement = `{
	"alias": "Secret Banana",
	"version": "2.0",
	"deviceModel": "Windows",
	"deviceType": "desktop",
	"fingerprint": "random string",
	"port": 53317,
	"protocol": "https",
	"download": true,
	"announce": true
}`

func TestAnnouncementWireShape(t *testing.T) {
	announcement, err := DecodeAnnouncement([]byte(officialAnnouncement))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(announcement)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"alias", "version", "deviceModel", "deviceType", "fingerprint", "port", "protocol", "download"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("encoded announcement is missing flattened field %q: %s", key, encoded)
		}
	}
	var announce bool
	if err := json.Unmarshal(fields["announce"], &announce); err != nil || !announce {
		t.Errorf("announce = %s, want true", fields["announce"])
	}
}

func TestDecodeAnnouncement(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantErr    bool
		alias      string
		deviceType DeviceType
		protocol   Protocol
		announce   bool
	}{
		{
			name:       "official example",
			input:      officialAnnouncement,
			alias:      "Secret Banana",
			deviceType: DeviceDesktop,
			protocol:   ProtocolHTTPS,
			announce:   true,
		},
		{
			name:       "unknown device type falls back to desktop",
			input:      `{"alias":"Fridge","version":"2.2","deviceType":"fridge","fingerprint":"abc","port":53317,"protocol":"http","announce":true}`,
			alias:      "Fridge",
			deviceType: DeviceDesktop,
			protocol:   ProtocolHTTP,
			announce:   true,
		},
		{
			name:       "protocol case is normalized",
			input:      `{"alias":"peer","version":"2.2","fingerprint":"fp","port":53317,"protocol":"HTTPS","announce":false}`,
			alias:      "peer",
			deviceType: "",
			protocol:   ProtocolHTTPS,
			announce:   false,
		},
		{
			name:    "empty",
			input:   `{}`,
			wantErr: true,
		},
		{
			name:    "empty alias",
			input:   `{"alias":"","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "control character in alias",
			input:   `{"alias":"a\nb","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "oversized alias",
			input:   `{"alias":"` + strings.Repeat("a", 257) + `","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "empty version",
			input:   `{"alias":"a","version":"","fingerprint":"fp","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "oversized model",
			input:   `{"alias":"a","version":"2.2","deviceModel":"` + strings.Repeat("m", 257) + `","fingerprint":"fp","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "missing fingerprint",
			input:   `{"alias":"a","version":"2.2","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "oversized fingerprint",
			input:   `{"alias":"a","version":"2.2","fingerprint":"` + strings.Repeat("f", 257) + `","port":53317,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "zero port",
			input:   `{"alias":"a","version":"2.2","fingerprint":"fp","port":0,"protocol":"http"}`,
			wantErr: true,
		},
		{
			name:    "invalid protocol",
			input:   `{"alias":"a","version":"2.2","fingerprint":"fp","port":53317,"protocol":"ftp"}`,
			wantErr: true,
		},
		{
			name:    "trailing data",
			input:   `{"alias":"a","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"} garbage`,
			wantErr: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			announcement, err := DecodeAnnouncement([]byte(test.input))
			if test.wantErr {
				if err == nil {
					t.Fatalf("DecodeAnnouncement accepted invalid input: %#v", announcement)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if announcement.Alias != test.alias || announcement.DeviceType != test.deviceType || announcement.Protocol != test.protocol || announcement.Announce != test.announce {
				t.Errorf("decoded announcement = %#v", announcement)
			}
		})
	}
}

func TestDecodeRegister(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantErr  bool
		protocol Protocol
	}{
		{
			name:     "official shape",
			input:    `{"alias":"peer","version":"2.2","deviceModel":"Windows","deviceType":"desktop","fingerprint":"fp","port":53317,"protocol":"http","download":true}`,
			protocol: ProtocolHTTP,
		},
		{
			name:     "protocol case is normalized",
			input:    `{"alias":"peer","version":"2.2","fingerprint":"fp","port":53317,"protocol":"HTTPS"}`,
			protocol: ProtocolHTTPS,
		},
		{name: "empty", input: `{}`, wantErr: true},
		{name: "empty alias", input: `{"alias":"","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`, wantErr: true},
		{name: "control in alias", input: `{"alias":"a\u0000b","version":"2.2","fingerprint":"fp","port":53317,"protocol":"http"}`, wantErr: true},
		{name: "empty version", input: `{"alias":"peer","version":"","fingerprint":"fp","port":53317,"protocol":"http"}`, wantErr: true},
		{name: "oversized version", input: `{"alias":"peer","version":"` + strings.Repeat("1", 33) + `","fingerprint":"fp","port":53317,"protocol":"http"}`, wantErr: true},
		{name: "missing fingerprint", input: `{"alias":"peer","version":"2.2","port":53317,"protocol":"http"}`, wantErr: true},
		{name: "zero port", input: `{"alias":"peer","version":"2.2","fingerprint":"fp","port":0,"protocol":"http"}`, wantErr: true},
		{name: "invalid protocol", input: `{"alias":"peer","version":"2.2","fingerprint":"fp","port":53317,"protocol":"ftp"}`, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			info, err := DecodeRegister([]byte(test.input))
			if test.wantErr {
				if err == nil {
					t.Fatalf("DecodeRegister accepted invalid input: %#v", info)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if info.Protocol != test.protocol {
				t.Errorf("protocol = %q, want %q", info.Protocol, test.protocol)
			}
		})
	}
}

func TestDecodeRegisterResponse(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantErr     bool
		fingerprint string
	}{
		{
			name:        "official shape without port or protocol",
			input:       `{"alias":"Nice Orange","version":"2.0","deviceModel":"Samsung","deviceType":"mobile","fingerprint":"random string","download":true}`,
			fingerprint: "random string",
		},
		{
			name:  "fingerprint is optional over HTTPS",
			input: `{"alias":"peer","version":"2.2"}`,
		},
		{name: "empty alias", input: `{"alias":"","version":"2.2"}`, wantErr: true},
		{name: "empty version", input: `{"alias":"peer","version":""}`, wantErr: true},
		{name: "control in model", input: `{"alias":"peer","version":"2.2","deviceModel":"a\u0001b"}`, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, err := DecodeRegisterResponse([]byte(test.input))
			if test.wantErr {
				if err == nil {
					t.Fatalf("DecodeRegisterResponse accepted invalid input: %#v", response)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if response.Fingerprint != test.fingerprint {
				t.Errorf("fingerprint = %q, want %q", response.Fingerprint, test.fingerprint)
			}
		})
	}
}
