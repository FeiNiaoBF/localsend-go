package discovery

import (
	"net/netip"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

func TestStoreMergesDevicesByFingerprint(t *testing.T) {
	store := NewStore(10)
	first := Device{
		Alias:       "Old Name",
		Version:     "2.2",
		DeviceType:  v2.DeviceHeadless,
		Fingerprint: "peer-fingerprint",
		Confirmed:   false,
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.10"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		}},
		LastSeen: time.Unix(100, 0),
	}

	stored, isNew, changed, err := store.Upsert(first)
	if err != nil {
		t.Fatal(err)
	}
	if !isNew || !changed || stored.Alias != "Old Name" {
		t.Fatalf("unexpected first insert: new=%t changed=%t device=%#v", isNew, changed, stored)
	}

	second := first
	second.Alias = "New Name"
	second.Confirmed = true
	second.LastSeen = time.Unix(200, 0)
	second.Addresses = []Address{{
		IP:       netip.MustParseAddr("192.168.1.11"),
		Port:     53317,
		Protocol: v2.ProtocolHTTPS,
	}}

	stored, isNew, changed, err = store.Upsert(second)
	if err != nil {
		t.Fatal(err)
	}
	if isNew || !changed {
		t.Fatalf("expected an update: new=%t changed=%t", isNew, changed)
	}
	if store.Len() != 1 {
		t.Fatalf("store length = %d, want 1", store.Len())
	}
	if stored.Alias != "New Name" || !stored.Confirmed {
		t.Errorf("merged device not updated: %#v", stored)
	}
	if len(stored.Addresses) != 2 {
		t.Fatalf("addresses = %d, want 2", len(stored.Addresses))
	}
	if stored.Addresses[0].IP.String() != "192.168.1.10" || stored.Addresses[1].IP.String() != "192.168.1.11" {
		t.Errorf("addresses are not in stable order: %#v", stored.Addresses)
	}
}

func TestStoreIgnoresHeartbeatOnlyUpdate(t *testing.T) {
	store := NewStore(10)
	device := Device{
		Alias:       "peer",
		Version:     "2.2",
		Fingerprint: "peer-fingerprint",
		Confirmed:   true,
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.10"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		}},
		LastSeen: time.Unix(100, 0),
	}
	if _, _, _, err := store.Upsert(device); err != nil {
		t.Fatal(err)
	}

	device.LastSeen = time.Unix(200, 0)
	stored, isNew, changed, err := store.Upsert(device)
	if err != nil {
		t.Fatal(err)
	}
	if isNew || changed {
		t.Fatalf("heartbeat reported as change: new=%t changed=%t", isNew, changed)
	}
	if !stored.LastSeen.Equal(time.Unix(200, 0)) {
		t.Errorf("LastSeen was not refreshed: %s", stored.LastSeen)
	}
}

func TestStoreTouchRefreshesKnownDevice(t *testing.T) {
	store := NewStore(10)
	device := Device{
		Alias:       "peer",
		Fingerprint: "peer-fingerprint",
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.10"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		}},
		LastSeen: time.Unix(100, 0),
	}
	if _, _, _, err := store.Upsert(device); err != nil {
		t.Fatal(err)
	}
	if !store.Touch("peer-fingerprint", time.Unix(200, 0)) {
		t.Fatal("Touch returned false for a known device")
	}
	devices := store.Snapshot()
	if len(devices) != 1 || !devices[0].LastSeen.Equal(time.Unix(200, 0)) {
		t.Fatalf("LastSeen not refreshed: %#v", devices)
	}
	if store.Touch("unknown", time.Unix(300, 0)) {
		t.Fatal("Touch returned true for an unknown device")
	}
}

func TestStoreRemoveExpired(t *testing.T) {
	store := NewStore(10)
	for i, fingerprint := range []string{"oldest", "middle", "newest"} {
		_, _, _, err := store.Upsert(Device{
			Alias:       fingerprint,
			Fingerprint: fingerprint,
			Addresses: []Address{{
				IP:       netip.MustParseAddr("192.168.1.10"),
				Port:     uint16(53317 + i),
				Protocol: v2.ProtocolHTTP,
			}},
			LastSeen: time.Unix(int64(i), 0),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	removed := store.RemoveExpired(time.Unix(1, 0))
	if len(removed) != 2 || removed[0].Fingerprint != "middle" || removed[1].Fingerprint != "oldest" {
		t.Fatalf("unexpected removed devices: %#v", removed)
	}
	devices := store.Snapshot()
	if len(devices) != 1 || devices[0].Fingerprint != "newest" {
		t.Fatalf("unexpected remaining devices: %#v", devices)
	}
}

func TestStoreEvictsOldestDevice(t *testing.T) {
	store := NewStore(2)
	for i, fingerprint := range []string{"oldest", "middle", "newest"} {
		_, _, _, err := store.Upsert(Device{
			Alias:       fingerprint,
			Version:     "2.2",
			Fingerprint: fingerprint,
			Addresses: []Address{{
				IP:       netip.MustParseAddr("192.168.1.10"),
				Port:     uint16(53317 + i),
				Protocol: v2.ProtocolHTTP,
			}},
			LastSeen: time.Unix(int64(i), 0),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if store.Len() != 2 {
		t.Fatalf("store length = %d, want 2", store.Len())
	}
	for _, device := range store.Snapshot() {
		if device.Fingerprint == "oldest" {
			t.Fatal("oldest device was not evicted")
		}
	}
}

func TestStoreDoesNotClearConfirmedState(t *testing.T) {
	store := NewStore(10)
	device := Device{
		Alias:       "peer",
		Version:     "2.2",
		Fingerprint: "peer-fingerprint",
		Confirmed:   true,
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.10"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		}},
	}
	if _, _, _, err := store.Upsert(device); err != nil {
		t.Fatal(err)
	}

	device.Confirmed = false
	stored, isNew, changed, err := store.Upsert(device)
	if err != nil {
		t.Fatal(err)
	}
	if isNew || changed {
		t.Fatalf("downgrade reported as change: new=%t changed=%t", isNew, changed)
	}
	if !stored.Confirmed {
		t.Fatal("confirmed state was cleared")
	}
}

func TestStoreRejectsInvalidDevices(t *testing.T) {
	store := NewStore(10)
	validAddress := Address{IP: netip.MustParseAddr("192.168.1.10"), Port: 53317, Protocol: v2.ProtocolHTTP}

	tests := []Device{
		{Alias: "no fingerprint", Addresses: []Address{validAddress}},
		{Alias: "no address", Fingerprint: "fp"},
		{Alias: "zero port", Fingerprint: "fp", Addresses: []Address{{IP: netip.MustParseAddr("192.168.1.10"), Protocol: v2.ProtocolHTTP}}},
		{Alias: "bad protocol", Fingerprint: "fp", Addresses: []Address{{IP: netip.MustParseAddr("192.168.1.10"), Port: 53317, Protocol: "ftp"}}},
	}
	for _, device := range tests {
		if _, _, _, err := store.Upsert(device); err == nil {
			t.Errorf("expected error for %#v", device)
		}
	}
}

func TestStoreSnapshotIsIndependent(t *testing.T) {
	store := NewStore(10)
	_, _, _, err := store.Upsert(Device{
		Alias:       "peer",
		Fingerprint: "fp",
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.10"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	snapshot := store.Snapshot()
	snapshot[0].Alias = "mutated"
	snapshot[0].Addresses[0].Port = 1

	again := store.Snapshot()
	if again[0].Alias != "peer" || again[0].Addresses[0].Port != 53317 {
		t.Errorf("store was mutated through a snapshot: %#v", again[0])
	}
}
