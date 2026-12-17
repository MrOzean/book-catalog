package hlc

import (
	"testing"
	"time"
)

func TestParseAndOrder(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	a := FromTime(now, "device-a")
	b := FromTime(now, "device-b")
	if b.String() <= a.String() {
		t.Fatalf("lexicographic order mismatch: %s <= %s", b.String(), a.String())
	}
	parsed, err := Parse(a.String())
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if Compare(parsed, a) != 0 {
		t.Fatalf("parsed = %+v, want %+v", parsed, a)
	}
}

func TestReceiveAdvancesPastRemoteAndLocalClock(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	local := Timestamp{Physical: now.UnixNano(), Logical: 2, DeviceID: "device-a"}
	remote := Timestamp{Physical: now.UnixNano(), Logical: 5, DeviceID: "device-b"}
	got := Receive(local, remote, now)
	if got.Physical != now.UnixNano() || got.Logical != 6 || got.DeviceID != "device-a" {
		t.Fatalf("Receive() = %+v, want physical now logical 6 device-a", got)
	}
	// Часы локального устройства ушли назад — метка всё равно не откатывается.
	past := now.Add(-time.Hour)
	got = Receive(got, Timestamp{Physical: now.Add(time.Minute).UnixNano(), DeviceID: "device-b"}, past)
	if got.Physical != now.Add(time.Minute).UnixNano() {
		t.Fatalf("Receive() physical = %d, want remote physical", got.Physical)
	}
}

func TestClampFuture(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	future := Timestamp{Physical: now.Add(24 * time.Hour).UnixNano(), Logical: 7, DeviceID: "device-a"}
	clamped := ClampFuture(future, now, 5*time.Minute)
	if clamped.Physical != now.UnixNano() || clamped.Logical != 7 {
		t.Fatalf("ClampFuture() = %+v, want physical now logical 7", clamped)
	}
	honest := Timestamp{Physical: now.Add(time.Minute).UnixNano(), DeviceID: "device-a"}
	if got := ClampFuture(honest, now, 5*time.Minute); Compare(got, honest) != 0 {
		t.Fatalf("honest timestamp clamped: %+v", got)
	}
}
