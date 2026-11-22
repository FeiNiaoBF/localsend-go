// Package v2 implements the LocalSend v2.2 wire types; the wire version is "2.2".
package v2

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Version is the major.minor protocol version carried in JSON payloads.
	Version = "2.2"

	// RegisterPath is the two-way discovery endpoint.
	RegisterPath = "/api/localsend/v2/register"

	// InfoPath is the debugging endpoint. It is no longer used for discovery.
	InfoPath = "/api/localsend/v2/info"

	// DefaultMulticastAddress is the default LocalSend multicast group and port.
	DefaultMulticastAddress = "224.0.0.167:53317"

	// DefaultPort is the default HTTP and multicast port.
	DefaultPort = 53317
)

const (
	maxAliasBytes      = 256
	maxVersionBytes    = 32
	maxModelBytes      = 256
	maxFingerprintSize = 256
)

// Protocol is the transport scheme used by a device's HTTP server.
type Protocol string

const (
	ProtocolHTTP  Protocol = "http"
	ProtocolHTTPS Protocol = "https"
)

func (p Protocol) Valid() bool {
	return p == ProtocolHTTP || p == ProtocolHTTPS
}

func (p *Protocol) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch Protocol(strings.ToLower(value)) {
	case ProtocolHTTP:
		*p = ProtocolHTTP
	case ProtocolHTTPS:
		*p = ProtocolHTTPS
	default:
		return fmt.Errorf("invalid protocol %q", value)
	}
	return nil
}

// DeviceType is display-only; unknown values decode as desktop.
type DeviceType string

const (
	DeviceMobile   DeviceType = "mobile"
	DeviceDesktop  DeviceType = "desktop"
	DeviceWeb      DeviceType = "web"
	DeviceHeadless DeviceType = "headless"
	DeviceServer   DeviceType = "server"
)

func (d DeviceType) Valid() bool {
	switch d {
	case DeviceMobile, DeviceDesktop, DeviceWeb, DeviceHeadless, DeviceServer:
		return true
	default:
		return false
	}
}

func (d *DeviceType) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch DeviceType(strings.ToLower(value)) {
	case DeviceMobile:
		*d = DeviceMobile
	case DeviceDesktop:
		*d = DeviceDesktop
	case DeviceWeb:
		*d = DeviceWeb
	case DeviceHeadless:
		*d = DeviceHeadless
	case DeviceServer:
		*d = DeviceServer
	default:
		*d = DeviceDesktop
	}
	return nil
}

// DeviceInfo is sent in announcements and register requests.
type DeviceInfo struct {
	Alias       string     `json:"alias"`
	Version     string     `json:"version"`
	DeviceModel string     `json:"deviceModel,omitempty"`
	DeviceType  DeviceType `json:"deviceType,omitempty"`
	Fingerprint string     `json:"fingerprint"`
	Port        uint16     `json:"port"`
	Protocol    Protocol   `json:"protocol"`
	Download    bool       `json:"download"`
}

// Validate checks the fields that are untrusted protocol input.
func (d DeviceInfo) Validate() error {
	if err := validateDeviceFields(d.Alias, d.Version, d.DeviceModel, d.DeviceType, d.Fingerprint, true); err != nil {
		return err
	}
	if d.Port == 0 {
		return fmt.Errorf("port must not be zero")
	}
	if !d.Protocol.Valid() {
		return fmt.Errorf("invalid protocol %q", d.Protocol)
	}
	return nil
}

// Announcement is a multicast message; Announce=false marks a UDP fallback.
type Announcement struct {
	DeviceInfo
	Announce bool `json:"announce"`
}

// Validate checks an incoming announcement.
func (a Announcement) Validate() error {
	return a.DeviceInfo.Validate()
}

// RegisterResponse omits port and protocol; the caller already knows them.
type RegisterResponse struct {
	Alias       string     `json:"alias"`
	Version     string     `json:"version"`
	DeviceModel string     `json:"deviceModel,omitempty"`
	DeviceType  DeviceType `json:"deviceType,omitempty"`
	Fingerprint string     `json:"fingerprint"`
	Download    bool       `json:"download"`
}

// Validate checks untrusted response fields; fingerprint is optional.
func (r RegisterResponse) Validate() error {
	return validateDeviceFields(r.Alias, r.Version, r.DeviceModel, r.DeviceType, r.Fingerprint, false)
}

func validateDeviceFields(alias, version, model string, deviceType DeviceType, fingerprint string, requireFingerprint bool) error {
	if strings.TrimSpace(alias) == "" {
		return fmt.Errorf("alias must not be empty")
	}
	if len(alias) > maxAliasBytes || !utf8.ValidString(alias) {
		return fmt.Errorf("alias must be valid UTF-8 and at most %d bytes", maxAliasBytes)
	}
	if containsControl(alias) {
		return fmt.Errorf("alias must not contain control characters")
	}
	if version == "" || len(version) > maxVersionBytes || containsControl(version) {
		return fmt.Errorf("version must be 1-%d printable bytes", maxVersionBytes)
	}
	if len(model) > maxModelBytes || containsControl(model) || !utf8.ValidString(model) {
		return fmt.Errorf("deviceModel must be valid UTF-8, at most %d bytes, and printable", maxModelBytes)
	}
	if deviceType != "" && !deviceType.Valid() {
		return fmt.Errorf("invalid deviceType %q", deviceType)
	}
	if requireFingerprint && fingerprint == "" {
		return fmt.Errorf("fingerprint must be 1-%d printable bytes", maxFingerprintSize)
	}
	if fingerprint != "" && (len(fingerprint) > maxFingerprintSize || containsControl(fingerprint)) {
		return fmt.Errorf("fingerprint must be 1-%d printable bytes", maxFingerprintSize)
	}
	return nil
}

func containsControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// DecodeAnnouncement parses one UDP datagram.
func DecodeAnnouncement(data []byte) (Announcement, error) {
	var announcement Announcement
	if err := json.Unmarshal(data, &announcement); err != nil {
		return Announcement{}, fmt.Errorf("decode announcement: %w", err)
	}
	if err := announcement.Validate(); err != nil {
		return Announcement{}, fmt.Errorf("validate announcement: %w", err)
	}
	return announcement, nil
}

// DecodeRegister parses a register request body.
func DecodeRegister(data []byte) (DeviceInfo, error) {
	var info DeviceInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return DeviceInfo{}, fmt.Errorf("decode register request: %w", err)
	}
	if err := info.Validate(); err != nil {
		return DeviceInfo{}, fmt.Errorf("validate register request: %w", err)
	}
	return info, nil
}

// DecodeRegisterResponse parses a register response body.
func DecodeRegisterResponse(data []byte) (RegisterResponse, error) {
	var response RegisterResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return RegisterResponse{}, fmt.Errorf("decode register response: %w", err)
	}
	if err := response.Validate(); err != nil {
		return RegisterResponse{}, fmt.Errorf("validate register response: %w", err)
	}
	return response, nil
}
