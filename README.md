# Nodus

Control center ringan untuk `scrcpy`, `gnirehtet`, transfer file offline, dan pengiriman teks/link cepat antara HP Android dan Windows lewat kabel USB (ADB), dalam satu file `.exe` tanpa jendela terminal tambahan.

## Unduh

- **Windows 64-bit (`Nodus.exe`):** tersedia di halaman [Releases](https://github.com/alfavz/nodus/releases/latest).

## Tampilan

![Tampilan Nodus di Windows](assets/screenshot-desktop.png)

## Fitur Utama

- **Tanpa Jendela Terminal Hitam:** `adb`, `gnirehtet`, dan `scrcpy` dijalankan di background memakai flag Windows `CREATE_NO_WINDOW`. Semua catatan log ditampung di tab **Log & Pengaturan**, dan proses `scrcpy`/`gnirehtet` otomatis dimatikan rapi saat Nodus ditutup.
- **Monitor Perangkat Real-time:** suhu baterai (`°C` dengan indikator Adem / Hangat / Panas), persentase dan status pengisian daya, serta kapasitas penyimpanan HP.
- **Preset Mirror 1-Klik (`scrcpy`):**
  - **Mode Adem (Baca Komik):** `20 fps`, `1080p`, `2M`, layar fisik HP mati (`-S`), tanpa audio.
  - **Mode Seimbang:** `30 fps`, `1280p`, `4M`, layar HP mati, dengan audio.
  - **Mode Full 60fps:** resolusi dan frame rate penuh dengan audio.
  - **Preset Custom:** atur sendiri FPS, resolusi, bitrate, status layar, dan audio.
  - Mengganti preset saat mirror aktif otomatis hanya me-restart jendela `scrcpy` tanpa memutus koneksi `adb` atau `gnirehtet`.
- **Internet USB (`gnirehtet`):** 1-klik nyala/mati dengan pembersihan otomatis proses lama agar tidak bentrok port `31416` (`os error 10048`), plus tombol **Install `gnirehtet.apk`** dengan bypass target SDK lama untuk Android 14+.
- **Mode Tanpa Kabel (Wi-Fi ADB):** aktifkan port `5555` dalam 1 klik dan hubungkan lewat Wi-Fi lokal.
- **Screenshot 1-Klik:** langsung tersimpan ke `Downloads\Nodus\Screenshots` dan disalin ke clipboard Windows (`Ctrl+V`).
- **Transfer File Offline & Install APK:** drag-and-drop file Laptop ke HP (`/sdcard/Download`, `Pictures`, `Documents`, `Music`, `Movies`), browser folder HP untuk tarik file ke PC (`adb pull`), serta install `.apk` langsung.
- **Teks & Link Cepat:** buka URL langsung di browser HP, ketik teks ASCII ke kolom aktif HP, dan simpan riwayat catatan secara lokal.

## Cara Pakai di Windows

### Prasyarat
- Windows 10/11 64-bit (memakai Microsoft Edge WebView2 Runtime bawaan Windows).
- Paket [scrcpy](https://github.com/Genymobile/scrcpy/releases/latest) (sudah termasuk `adb.exe` dan `scrcpy.exe`).
- Opsional untuk internet USB: [gnirehtet (versi Rust Win64)](https://github.com/Genymobile/gnirehtet/releases).

### Langkah Menjalankan
1. Ekstrak `scrcpy` dan `gnirehtet` ke folder yang sama, lalu taruh `Nodus.exe` di folder tersebut (atau taruh di mana saja — Nodus otomatis memindai folder `Downloads\scrcpy*`).
2. Di HP Android, aktifkan **Debugging USB** di *Opsi Pengembang*. Khusus Samsung keluaran baru, matikan **Pemblokir Otomatis (Auto Blocker)** di *Keamanan dan Privasi* jika koneksi ADB ditolak.
3. Colok kabel USB lalu jalankan `Nodus.exe`. Jika muncul peringatan SmartScreen karena aplikasi belum memiliki sertifikat berbayar, pilih **More info -> Run anyway**.

## Struktur Project

- `cmd/nodus/` - Entry point Windows WebView2 (`main_windows.go`), resource ikon (`rsrc_windows_amd64.syso`), dan runner dev non-Windows (`main_other.go`).
- `internal/adb/` - Auto-discovery tools, parsing telemetri baterai/suhu/storage, browser file `/sdcard`, push/pull, screenshot, install APK, dan kontrol ADB.
- `internal/runner/` - Manajemen proses `scrcpy` & `gnirehtet` tanpa terminal serta ring-buffer log.
- `internal/clipboard/` - Integrasi clipboard Windows native (`CF_UNICODETEXT` dan `CF_DIB`).
- `internal/config/` - Penyimpanan preferensi & riwayat catatan lokal secara atomik.
- `internal/server/` - HTTP router lokal untuk UI embedded dan streaming upload file.
- `ui/` - Antarmuka WebView2 (HTML/CSS/JS tanpa framework eksternal).

## Cara Build Lokal

Membutuhkan Go 1.22+:

```bash
go test -v ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H windowsgui" -o Nodus.exe ./cmd/nodus
```
