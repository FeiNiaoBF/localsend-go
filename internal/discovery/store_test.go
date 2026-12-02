package discovery

import (
	"net/netip"
	"testing"
	"time"

	v2 "localsend-go/internal/protocol/v2"
)

func TestStoreUpsertMergesByFingerprint(t *testing.T) {
	store := NewStore(10)
	base := Device{
		Alias:       "Old Name",
		Version:     "2.2",
		Fingerprint: "peer",
		Addresses: []Address{{
			IP:       netip.MustParseAddr("192.168.1.10"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		}},
		LastSeen: time.Unix(100, 0),
	}

	stored, isNew, changed, err := store.Upsert(base)
	if err != nil {
		t.Fatal(err)
	}
	if !isNew || !changed || stored.Alias != "Old Name" {
		t.Fatalf("first insert: new=%t changed=%t device=%#v", isNew, changed, stored)
	}

	heartbeat := base
	heartbeat.LastSeen = time.Unix(200, 0)
	stored, isNew, changed, err = store.Upsert(heartbeat)
	if err != nil {
		t.Fatal(err)
	}
	if isNew || changed {
		t.Fatalf("heartbeat reported as change: new=%t changed=%t", isNew, changed)
	}
	if !stored.LastSeen.Equal(heartbeat.LastSeen) {
		t.Errorf("LastSeen = %s, want %s", stored.LastSeen, heartbeat.LastSeen)
	}

	updated := base
	updated.Alias = "New Name"
	updated.Confirmed = true
	updated.LastSeen = time.Unix(300, 0)
	updated.Addresses = []Address{
		{
			IP:       netip.MustParseAddr("192.168.1.11"),
			Port:     53317,
			Protocol: v2.ProtocolHTTPS,
		},
		{
			IP:       netip.MustParseAddr("127.0.0.1"),
			Port:     53317,
			Protocol: v2.ProtocolHTTP,
		},
	}
	stored, isNew, changed, err = store.Upsert(updated)
	if err != nil {
		t.Fatal(err)
	}
	if isNew || !changed {
		t.Fatalf("update: new=%t changed=%t", isNew, changed)
	}
	if stored.Alias != "New Name" || !stored.Confirmed {
		t.Errorf("merged device not updated: %#v", stored)
	}
	if len(stored.Addresses) != 3 {
		t.Fatalf("addresses = %#v, want 3 merged addresses", stored.Addresses)
	}
	if stored.Addresses[0].IP != netip.MustParseAddr("192.168.1.10") || stored.Addresses[1].IP != netip.MustParseAddr("192.168.1.11") {
		t.Errorf("preferred address order = %#v, want non-loopback addresses first", stored.Addresses)
	}
	if !stored.Addresses[2].IP.IsLoopback() {
		t.Errorf("loopback address = %#v, want last", stored.Addresses[2])
	}

	store.Upsert(base)
	if len(store.Snapshot()) != 1 {
		t.Errorf("fingerprint was not deduplicated: %#v", store.Snapshot())
	}
}

func TestStoreDoesNotClearConfirmedState(t *testing.T) {
	store := NewStore(10)
	device := storeTestDevice("peer", "192.168.1.10", 53317, time.Unix(100, 0))
	device.Confirmed = true
	device.FingerprintVerified = true
	if _, _, _, err := store.Upsert(device); err != nil {
		t.Fatal(err)
	}

	device.Confirmed = false
	device.FingerprintVerified = false
	stored, isNew, changed, err := store.Upsert(device)
	if err != nil {
		t.Fatal(err)
	}
	if isNew || changed {
		t.Fatalf("downgrade reported as change: new=%t changed=%t", isNew, changed)
	}
	if !stored.Confirmed || !stored.FingerprintVerified {
		t.Errorf("verification state was cleared: %#v", stored)
	}
}

func TestStoreRejectsInvalidDevices(t *testing.T) {
	tests := []struct {
		name   string
		device Device
	}{
		{
			name: "missing fingerprint",
			device: Device{
				Alias: "peer",
				Addresses: []Address{{
					IP:       netip.MustParseAddr("192.168.1.10"),
					Port:     53317,
					Protocol: v2.ProtocolHTTP,
				}},
			},
		},
		{
			name:   "no address",
			device: Device{Alias: "peer", Fingerprint: "peer"},
		},
		{
			name: "zero port",
			device: Device{
				Alias:       "peer",
				Fingerprint: "peer",
				Addresses:   []Address{{IP: netip.MustParseAddr("192.168.1.10"), Protocol: v2.ProtocolHTTP}},
			},
		},
		{
			name: "invalid protocol",
			device: Device{
				Alias:       "peer",
				Fingerprint: "peer",
				Addresses:   []Address{{IP: netip.MustParseAddr("192.168.1.10"), Port: 53317, Protocol: "ftp"}},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, _, err := NewStore(10).Upsert(test.device); err == nil {
				t.Fatal("Upsert accepted an invalid device")
			}
		})
	}
}

func TestStoreEvictsOldestDevice(t *testing.T) {
	store := NewStore(2)
	for index, fingerprint := range []string{"oldest", "middle", "newest"} {
		device := storeTestDevice(fingerprint, "192.168.1.10", uint16(53317+index), time.Unix(int64(index), 0))
		if _, _, _, err := store.Upsert(device); err != nil {
			t.Fatal(err)
		}
	}
	if store.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", store.Len())
	}
	for _, device := range store.Snapshot() {
		if device.Fingerprint == "oldest" {
			t.Fatal("oldest device was not evicted")
		}
	}
}

func TestStoreTouchAndRemoveExpired(t *testing.T) {
	store := NewStore(10)
	for index, fingerprint := range []string{"oldest", "middle", "newest"} {
		device := storeTestDevice(fingerprint, "192.168.1.10", uint16(53317+index), time.Unix(int64(index), 0))
		if _, _, _, err := store.Upsert(device); err != nil {
			t.Fatal(err)
		}
	}
	if store.Touch("missing", time.Unix(300, 0)) {
		t.Fatal("Touch reported an unknown device")
	}
	if !store.Touch("newest", time.Unix(10, 0)) {
		t.Fatal("Touch did not refresh a known device")
	}

	removed := store.RemoveExpired(time.Unix(1, 0))
	if len(removed) != 2 || removed[0].Fingerprint != "middle" || removed[1].Fingerprint != "oldest" {
		t.Fatalf("removed = %#v, want middle then oldest", removed)
	}
	snapshot := store.Snapshot()
	if len(snapshot) != 1 || snapshot[0].Fingerprint != "newest" || !snapshot[0].LastSeen.Equal(time.Unix(10, 0)) {
		t.Fatalf("remaining = %#v, want refreshed newest", snapshot)
	}
}

func TestStoreSnapshotIsDetachedAndSorted(t *testing.T) {
	store := NewStore(10)
	for index, fingerprint := range []string{"older", "newer"} {
		device := storeTestDevice(fingerprint, "192.168.1.10", uint16(53317+index), time.Unix(int64(index+1), 0))
		if _, _, _, err := store.Upsert(device); err != nil {
			t.Fatal(err)
		}
	}

	snapshot := store.Snapshot()
	if len(snapshot) != 2 || snapshot[0].Fingerprint != "newer" || snapshot[1].Fingerprint != "older" {
		t.Fatalf("snapshot order = %#v, want most recently seen first", snapshot)
	}
	snapshot[0].Alias = "mutated"
	snapshot[0].Addresses[0].Port = 1
	again := store.Snapshot()
	if again[0].Alias == "mutated" || again[0].Addresses[0].Port == 1 {
		t.Errorf("store mutated through snapshot: %#v", again[0])
	}
}

func TestDevicePrimaryAddress(t *testing.T) {
	device := storeTestDevice("peer", "192.168.1.10", 53317, time.Unix(1, 0))
	if address, ok := device.PrimaryAddress(); !ok || address.Port != 53317 {
		t.Errorf("PrimaryAddress() = %#v, %t", address, ok)
	}
	if _, ok := (Device{}).PrimaryAddress(); ok {
		t.Error("PrimaryAddress() reported an address for an empty device")
	}
}

func storeTestDevice(fingerprint, ip string, port uint16, seen time.Time) Device {
	return Device{
		Alias:       fingerprint,
		Version:     "2.2",
		Fingerprint: fingerprint,
		Addresses: []Address{{
			IP:       netip.MustParseAddr(ip),
			Port:     port,
			Protocol: v2.ProtocolHTTP,
		}},
		LastSeen: seen,
	}
}
