# Layanan AI Cosmic (Go)

Modul Go untuk bagian Cosmic di luar editor. Fase 1 berisi **penerjemah Edit Plan**: membaca Edit Plan (`*.editplan.json`), menyuruh editor membangun proyeknya lewat MCP, memverifikasi hasilnya, dan bisa me-render video. Belum ada AI di sini; AI masuk di Fase 2.

## Paket

| Paket | Isi |
| --- | --- |
| `editplan` | Format Edit Plan v1: tipe data, JSON Schema (`editplan.schema.json`, ikut dibenamkan ke program), dan pemeriksaan yang tidak bisa diungkapkan schema (waktu di dalam tahap, urutan tahap, transisi, bentrokan shake dan whip). |
| `editor` | Klien MCP untuk `cosmic-cli mcp`: wajib dengan read root dan write root, `Batch` untuk banyak perintah engine sekaligus, `Tool` untuk tool MCP lain. Antarmuka `Editor` bisa diganti (mode bridge ke editor yang terbuka untuk Fase 3). |
| `translate` | Edit Plan → perintah engine, ditambah daftar pengecekan. Kamus 9 efek gabungan dan entri efek umum (semua efek editor lewat nama). |
| `apply` | Menjalankan semuanya dalam satu sesi editor: komposisi, impor footage, langkah-langkah, simpan, verifikasi. |
| `cmd/cosmic-editplan` | Program baris perintah. |

## Pemakaian

```powershell
cd cosmic\ai-service
go build -o $env:TEMP\cosmic-editplan.exe .\cmd\cosmic-editplan

# Periksa sebuah Edit Plan
& $env:TEMP\cosmic-editplan.exe validate examples\hook-vertical.editplan.json

# Bangun, verifikasi, dan render
& $env:TEMP\cosmic-editplan.exe apply examples\hook-vertical.editplan.json `
    -o D:\Editing\EffectCraft\mcp-test\cosmic-f1\hook.ecproj `
    --render D:\Editing\EffectCraft\mcp-test\cosmic-f1\hook.mp4 `
    --cli D:\Coding\Cosmic\bin\cosmic-cli.exe `
    --footage-dir D:\Editing\EffectCraft\mcp-test
```

- Path footage di Edit Plan boleh relatif; dihitung dari folder Edit Plan, atau dari `--footage-dir`.
- Batas akses editor (aturan `AGENTS.md` nomor 18): secara default editor hanya boleh **membaca** folder footage dan folder output, dan hanya boleh **menulis** folder output. Ganti dengan `--read-root` dan `--write-root` (bisa diulang).
- Verifikasi menyimpan frame uji di `<output>.verify\`. `--no-verify` melewatinya, `--report FILE` menulis laporan JSON.
- Kode keluar: 0 selesai dan semua pengecekan lulus, 1 error, 2 proyek terbangun tapi ada pengecekan yang gagal.

## Test

```powershell
go vet ./...
go test ./...
```

Test unit tidak butuh editor. Test integrasi (`editor`, `apply`) berjalan terhadap editor sungguhan kalau dua variabel ini diisi, dan dilewati kalau tidak:

```powershell
$env:COSMIC_CLI = "D:\Coding\Cosmic\bin\cosmic-cli.exe"
$env:COSMIC_FOOTAGE = "D:\Editing\EffectCraft\mcp-test\Footage.mp4"   # video 1920x1080, minimal ~20 detik
go test ./...
```

## Dependensi

- `github.com/santhosh-tekuri/jsonschema/v6` v6.0.2 (Apache-2.0), dengan `golang.org/x/text` (BSD-3-Clause).
- Go 1.23.
