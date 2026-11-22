package discovery

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

const (
	defaultMaxDevices     = 1024
	maxAddressesPerDevice = 8
)

// Address is one confirmed or announced way to reach a device.
type Address struct {
	IP       netip.Addr  `json:"ip"`
	Port     uint16      `json:"port"`
	Protocol v2.Protocol `json:"protocol"`
}

func (a Address) String() string {
	return fmt.Sprintf("%s (%s)", net.JoinHostPort(a.IP.String(), strconv.Itoa(int(a.Port))), a.Protocol)
}

func (a Address) valid() bool {
	return a.IP.IsValid() && a.Port != 0 && a.Protocol.Valid()
}

// Device is the merged state of one peer, deduplicated by fingerprint.
type Device struct {
	Alias       string        `json:"alias"`
	Version     string        `json:"version"`
	DeviceModel string        `json:"deviceModel,omitempty"`
	DeviceType  v2.DeviceType `json:"deviceType,omitempty"`
	Fingerprint string        `json:"fingerprint"`
	Download    bool          `json:"download"`

	// Confirmed means the device answered HTTP(S) register, not that transfer works.
	Confirmed bool `json:"confirmed"`
	// FingerprintVerified means Fingerprint came from a TLS certificate.
	FingerprintVerified bool `json:"fingerprintVerified"`

	Addresses []Address `json:"addresses"`
	LastSeen  time.Time `json:"lastSeen"`
}

// PrimaryAddress returns the preferred address: non-loopback before loopback,
// then a stable address order.
func (d Device) PrimaryAddress() (Address, bool) {
	if len(d.Addresses) == 0 {
		return Address{}, false
	}
	return d.Addresses[0], true
}

// Store keeps discovered devices deduplicated by fingerprint.
type Store struct {
	mu      sync.Mutex
	max     int
	devices map[string]Device
}

// NewStore creates a bounded store. A non-positive max uses the default.
func NewStore(max int) *Store {
	if max <= 0 {
		max = defaultMaxDevices
	}
	return &Store{
		max:     max,
		devices: make(map[string]Device),
	}
}

// Upsert merges d; changed excludes LastSeen-only updates.
func (s *Store) Upsert(d Device) (stored Device, isNew bool, changed bool, err error) {
	if d.Fingerprint == "" {
		return Device{}, false, false, fmt.Errorf("fingerprint must not be empty")
	}
	if d.LastSeen.IsZero() {
		d.LastSeen = time.Now()
	}
	d.Addresses = validAddresses(d.Addresses)
	if len(d.Addresses) == 0 {
		return Device{}, false, false, fmt.Errorf("device has no valid address")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, found := s.devices[d.Fingerprint]
	if !found && len(s.devices) >= s.max {
		s.evictOldestLocked()
	}
	merged := mergeAddresses(d.Addresses, existing.Addresses)
	if found {
		d.Confirmed = d.Confirmed || existing.Confirmed
		d.FingerprintVerified = d.FingerprintVerified || existing.FingerprintVerified
	}
	changed = !found ||
		existing.Alias != d.Alias ||
		existing.Version != d.Version ||
		existing.DeviceModel != d.DeviceModel ||
		existing.DeviceType != d.DeviceType ||
		existing.Download != d.Download ||
		existing.Confirmed != d.Confirmed ||
		existing.FingerprintVerified != d.FingerprintVerified ||
		!sameAddressSet(existing.Addresses, merged)
	if found && !changed {
		// Keep the stable address order instead of reordering equal sets.
		d.Addresses = existing.Addresses
	} else {
		d.Addresses = merged
	}
	s.devices[d.Fingerprint] = cloneDevice(d)
	return cloneDevice(d), !found, changed, nil
}

// Snapshot returns a copy of all devices, most recently seen first.
func (s *Store) Snapshot() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make([]Device, 0, len(s.devices))
	for _, device := range s.devices {
		result = append(result, cloneDevice(device))
	}
	slices.SortFunc(result, func(a, b Device) int {
		if c := b.LastSeen.Compare(a.LastSeen); c != 0 {
			return c
		}
		return cmp.Compare(a.Fingerprint, b.Fingerprint)
	})
	return result
}

// Touch refreshes LastSeen for an existing device.
func (s *Store) Touch(fingerprint string, at time.Time) bool {
	if at.IsZero() {
		at = time.Now()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	device, exists := s.devices[fingerprint]
	if !exists {
		return false
	}
	device.LastSeen = at
	s.devices[fingerprint] = device
	return true
}

// RemoveExpired deletes devices at or before cutoff and returns them sorted.
func (s *Store) RemoveExpired(cutoff time.Time) []Device {
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := make([]Device, 0)
	for fingerprint, device := range s.devices {
		if !device.LastSeen.After(cutoff) {
			removed = append(removed, cloneDevice(device))
			delete(s.devices, fingerprint)
		}
	}
	slices.SortFunc(removed, func(a, b Device) int {
		return cmp.Compare(a.Fingerprint, b.Fingerprint)
	})
	return removed
}

// Len returns the stored device count.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.devices)
}

func (s *Store) evictOldestLocked() {
	var oldestKey string
	var oldest time.Time
	for key, device := range s.devices {
		if oldestKey == "" || device.LastSeen.Before(oldest) {
			oldestKey = key
			oldest = device.LastSeen
		}
	}
	if oldestKey != "" {
		delete(s.devices, oldestKey)
	}
}

func validAddresses(addresses []Address) []Address {
	result := make([]Address, 0, len(addresses))
	for _, address := range addresses {
		if address.valid() {
			address.IP = address.IP.Unmap()
			result = append(result, address)
		}
	}
	return result
}

// mergeAddresses deduplicates addresses and returns a stable, preferred order.
func mergeAddresses(newer, older []Address) []Address {
	result := make([]Address, 0, len(newer)+len(older))
	seen := make(map[Address]struct{}, len(newer)+len(older))
	add := func(address Address) {
		if _, ok := seen[address]; ok {
			return
		}
		seen[address] = struct{}{}
		result = append(result, address)
	}
	for _, address := range newer {
		add(address)
	}
	for _, address := range older {
		add(address)
	}
	slices.SortFunc(result, func(a, b Address) int {
		if a.IP.IsLoopback() != b.IP.IsLoopback() {
			if a.IP.IsLoopback() {
				return 1
			}
			return -1
		}
		if c := a.IP.Compare(b.IP); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Port, b.Port); c != 0 {
			return c
		}
		return cmp.Compare(a.Protocol, b.Protocol)
	})
	if len(result) > maxAddressesPerDevice {
		result = result[:maxAddressesPerDevice]
	}
	return result
}

func sameAddressSet(left, right []Address) bool {
	if len(left) != len(right) {
		return false
	}
	set := make(map[Address]struct{}, len(left))
	for _, address := range left {
		set[address] = struct{}{}
	}
	for _, address := range right {
		if _, ok := set[address]; !ok {
			return false
		}
	}
	return true
}

func cloneDevice(device Device) Device {
	device.Addresses = append([]Address(nil), device.Addresses...)
	return device
}
