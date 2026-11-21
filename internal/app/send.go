package app

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

const targetSettleWindow = 500 * time.Millisecond

// ResolveTarget resolves an alias, fingerprint, or explicit URL into a send
// target. Alias resolution waits for discovery and rejects ambiguous names.
func (a *App) ResolveTarget(ctx context.Context, ref, fingerprint string, timeout time.Duration) (Target, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Target{}, fmt.Errorf("target must not be empty")
	}
	if isTargetURL(ref) {
		return targetFromURL(ref, fingerprint)
	}
	if strings.TrimSpace(fingerprint) != "" {
		normalized, err := normalizeFingerprint(fingerprint)
		if err != nil {
			return Target{}, fmt.Errorf("fingerprint: %w", err)
		}
		fingerprint = normalized
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return a.resolveDiscoveredTarget(ctx, ref, fingerprint, timeout)
}

func (a *App) resolveDiscoveredTarget(ctx context.Context, ref, fingerprint string, timeout time.Duration) (Target, error) {
	return resolveTarget(ctx, a.Devices(), a.Events(), ref, fingerprint, timeout)
}

func resolveTarget(ctx context.Context, initial []Device, events <-chan Event, ref, fingerprint string, timeout time.Duration) (Target, error) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	candidates := make(map[string]Device)
	consider := func(device Device) {
		if !deviceMatches(device, ref, fingerprint) {
			return
		}
		candidates[device.Fingerprint] = device
	}

	for _, device := range initial {
		consider(device)
	}

	fingerprintRef := looksFingerprint(ref)
	var settleTimer *time.Timer
	var settleC <-chan time.Time
	startSettle := func() {
		if settleTimer == nil && !fingerprintRef {
			settleTimer = time.NewTimer(targetSettleWindow)
			settleC = settleTimer.C
		}
	}
	if len(readyDevices(candidates)) > 0 {
		startSettle()
	}
	if settleTimer != nil {
		defer settleTimer.Stop()
	}

	for {
		ready := readyDevices(candidates)
		if fingerprintRef && len(ready) > 0 {
			break
		}
		if !fingerprintRef && len(ready) > 0 {
			startSettle()
		}
		select {
		case event, ok := <-events:
			if !ok {
				goto done
			}
			if event.Removed {
				delete(candidates, event.Device.Fingerprint)
				continue
			}
			consider(event.Device)
			if !fingerprintRef && len(readyDevices(candidates)) > 0 {
				startSettle()
			}
		case <-settleC:
			goto done
		case <-waitCtx.Done():
			goto done
		}
	}

done:
	if err := ctx.Err(); err != nil {
		return Target{}, err
	}
	ready := readyDevices(candidates)
	switch len(ready) {
	case 0:
		if len(candidates) == 0 {
			return Target{}, fmt.Errorf("no LocalSend device matching %q discovered within %s", ref, timeout)
		}
		return Target{}, fmt.Errorf("device matching %q was found but is not confirmed or not fingerprint-verified over HTTPS", ref)
	case 1:
		return targetFromDevice(ready[0], fingerprint)
	}
	fingerprints := make([]string, 0, len(ready))
	for _, device := range ready {
		fingerprints = append(fingerprints, device.Fingerprint)
	}
	sort.Strings(fingerprints)
	return Target{}, fmt.Errorf("multiple devices match %q; use a fingerprint: %s", ref, strings.Join(fingerprints, ", "))
}

func readyDevices(candidates map[string]Device) []Device {
	ready := make([]Device, 0, len(candidates))
	for _, device := range candidates {
		if deviceReadyForSend(device) {
			ready = append(ready, device)
		}
	}
	return ready
}

func deviceReadyForSend(device Device) bool {
	if len(device.Addresses) == 0 {
		return false
	}
	hasHTTPS := false
	for _, address := range device.Addresses {
		if address.Protocol == v2.ProtocolHTTPS {
			hasHTTPS = true
			break
		}
	}
	if !hasHTTPS {
		return true
	}
	return device.Confirmed && device.FingerprintVerified && strings.TrimSpace(device.Fingerprint) != ""
}

func deviceMatches(device Device, ref, fingerprint string) bool {
	if fingerprint != "" && !strings.EqualFold(device.Fingerprint, fingerprint) {
		return false
	}
	if strings.EqualFold(device.Fingerprint, ref) {
		return true
	}
	return device.Alias == ref
}

func targetFromDevice(device Device, fingerprint string) (Target, error) {
	hasHTTPS := false
	for _, address := range device.Addresses {
		if address.Protocol == v2.ProtocolHTTPS {
			hasHTTPS = true
			break
		}
	}

	if hasHTTPS {
		if !device.Confirmed || !device.FingerprintVerified {
			return Target{}, fmt.Errorf("device %q has an HTTPS address but its fingerprint was not verified over TLS", device.Alias)
		}
		if fingerprint != "" && !strings.EqualFold(device.Fingerprint, fingerprint) {
			return Target{}, fmt.Errorf("device %q fingerprint does not match %s", device.Alias, fingerprint)
		}
		normalized, err := normalizeFingerprint(device.Fingerprint)
		if err != nil {
			return Target{}, fmt.Errorf("device %q: %w", device.Alias, err)
		}
		addresses := make([]Address, 0, len(device.Addresses))
		for _, address := range device.Addresses {
			if address.Protocol == v2.ProtocolHTTPS {
				addresses = append(addresses, Address{
					Protocol: address.Protocol,
					IP:       address.IP,
					Port:     address.Port,
				})
			}
		}
		return Target{Fingerprint: normalized, Addresses: addresses}, nil
	}

	if fingerprint != "" {
		return Target{}, fmt.Errorf("device %q has no HTTPS address to pin", device.Alias)
	}
	addresses := make([]Address, 0, len(device.Addresses))
	for _, address := range device.Addresses {
		addresses = append(addresses, Address{
			Protocol: address.Protocol,
			IP:       address.IP,
			Port:     address.Port,
		})
	}
	return Target{Addresses: addresses}, nil
}

func targetFromURL(ref, fingerprint string) (Target, error) {
	parsed, err := url.Parse(ref)
	if err != nil {
		return Target{}, fmt.Errorf("parse target URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != string(v2.ProtocolHTTP) && scheme != string(v2.ProtocolHTTPS) {
		return Target{}, fmt.Errorf("target URL must use http or https")
	}
	if parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return Target{}, fmt.Errorf("target URL must be an origin such as https://192.168.1.2:53317")
	}
	host := parsed.Hostname()
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return Target{}, fmt.Errorf("target host must be an IP address: %w", err)
	}
	port := uint16(v2.DefaultPort)
	if parsed.Port() != "" {
		value, err := strconv.ParseUint(parsed.Port(), 10, 16)
		if err != nil || value == 0 {
			return Target{}, fmt.Errorf("invalid target port %q", parsed.Port())
		}
		port = uint16(value)
	}

	protocol := v2.Protocol(scheme)
	target := Target{
		Addresses: []Address{{Protocol: protocol, IP: ip, Port: port}},
	}
	if protocol == v2.ProtocolHTTPS {
		normalized, err := normalizeFingerprint(fingerprint)
		if err != nil {
			return Target{}, err
		}
		target.Fingerprint = normalized
	} else if strings.TrimSpace(fingerprint) != "" {
		return Target{}, fmt.Errorf("fingerprint is only valid with an https target")
	}
	return target, nil
}

func isTargetURL(ref string) bool {
	lower := strings.ToLower(ref)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func looksFingerprint(value string) bool {
	_, err := normalizeFingerprint(value)
	return err == nil
}

func normalizeFingerprint(value string) (string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) != 64 {
		return "", fmt.Errorf("fingerprint must be 64 hex characters")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("fingerprint must be hex: %w", err)
	}
	return value, nil
}
