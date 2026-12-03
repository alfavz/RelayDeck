package adb

import "testing"

func TestParseDevices(t *testing.T) {
	sample := `* daemon not running; starting now at tcp:5037
* daemon started successfully
List of devices attached
R9RYA07L6PA            device product:a07 model:SM_A075F device:a07 transport_id:2
192.168.1.25:5555      unauthorized transport_id:3
`
	devs := ParseDevices(sample)
	if len(devs) != 2 {
		t.Fatalf("expected 2 devices, got %d", len(devs))
	}
	if devs[0].Serial != "R9RYA07L6PA" || devs[0].State != "device" || devs[0].Model != "SM A075F" || devs[0].TransportID != "2" {
		t.Fatalf("unexpected first device: %+v", devs[0])
	}
	if devs[1].Serial != "192.168.1.25:5555" || devs[1].State != "unauthorized" {
		t.Fatalf("unexpected second device: %+v", devs[1])
	}
}

func TestParseBattery(t *testing.T) {
	sample := `Current Battery Service state:
  AC powered: false
  USB powered: true
  Wireless powered: false
  status: 4
  level: 80
  temperature: 345
`
	b := ParseBattery(sample)
	if b.Level != 80 {
		t.Fatalf("expected level 80, got %d", b.Level)
	}
	if b.TempC != 34.5 || b.TempStatus != "adem" {
		t.Fatalf("unexpected temp: %+v", b)
	}
	if b.ChargingState != "paused" || b.Plugged != "usb" {
		t.Fatalf("unexpected power state: %+v", b)
	}

	hot := ParseBattery("status: 2\nUSB powered: true\nlevel: 95\ntemperature: 412\n")
	if hot.TempStatus != "panas" || hot.ChargingState != "charging" {
		t.Fatalf("expected panas/charging, got %+v", hot)
	}
}

func TestParseStorageDF(t *testing.T) {
	sample := `Filesystem     1K-blocks     Used Available Use% Mounted on
/dev/fuse      115241200 42100000  73141200  37% /storage/emulated
`
	s := ParseStorageDF(sample)
	if s.TotalBytes != 115241200*1024 || s.UsedPct != 37 {
		t.Fatalf("unexpected storage reading: %+v", s)
	}
}

func TestParseLSAndSanitize(t *testing.T) {
	if _, err := SanitizeRemotePath("/sdcard/../system"); err == nil {
		t.Fatalf("expected path traversal rejection")
	}
	if _, err := SanitizeRemotePath("/data/local/tmp"); err == nil {
		t.Fatalf("expected /data rejection")
	}
	clean, err := SanitizeRemotePath("/sdcard/Download/")
	if err != nil || clean != "/sdcard/Download" {
		t.Fatalf("unexpected clean path: %q err=%v", clean, err)
	}

	lsOut := `total 24
drwxrwx--- 4 root sdcard_rw 3488 2026-12-03 19:35 .
drwxrwx--- 8 root sdcard_rw 3488 2026-12-03 19:35 ..
-rw-rw---- 1 root sdcard_rw 6811013 2026-12-03 19:35 KomiKu Chapter 1.cbz
drwxrwx--- 2 root sdcard_rw 3488 2026-12-03 19:35 Screenshots
`
	entries := ParseLS("/sdcard/Download", lsOut)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if !entries[0].IsDir || entries[0].Name != "Screenshots" {
		t.Fatalf("expected folder first, got %+v", entries[0])
	}
	if entries[1].IsDir || entries[1].Name != "KomiKu Chapter 1.cbz" || entries[1].Size != 6811013 {
		t.Fatalf("unexpected file entry: %+v", entries[1])
	}
}

func TestParseWiFiIP(t *testing.T) {
	out := "192.168.1.0/24 dev wlan0 proto kernel scope link src 192.168.1.44 \n"
	if ip := ParseWiFiIP(out); ip != "192.168.1.44" {
		t.Fatalf("expected 192.168.1.44, got %q", ip)
	}
}
