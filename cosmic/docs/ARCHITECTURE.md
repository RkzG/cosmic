# Arsitektur

Dokumen ini adalah rancangan awal. Detail yang bergantung pada struktur kode EffectCraft harus dicek di repo (`docs/architecture.md` milik upstream) sebelum diimplementasikan.

## Komponen

```
┌─────────────────────────────────────────────────────────────┐
│ Editor (fork EffectCraft, Rust)                             │
│  ├─ kode inti upstream (sesedikit mungkin diubah)           │
│  └─ tambahan: panel AI, tampilan tahap, kunci layer         │
│        ▲ control channel (--control PORT) / bridge MCP      │
└────────┼────────────────────────────────────────────────────┘
         │
┌────────┴────────────────────────────────────────────────────┐
│ Layanan AI (Go)                                             │
│  ├─ orkestrator: alur 4 fase, status kebutuhan, tahap       │
│  ├─ klien model AI (analisis video, perencana)              │
│  ├─ penerjemah Edit Plan → perintah EffectCraft             │
│  ├─ inventaris: font sistem, efek bawaan, preset, plugin    │
│  └─ penyimpanan: riwayat, preferensi, preset (SQLite)       │
└────────┬────────────────────────────────────────────────────┘
         │
┌────────┴────────────────────────────────────────────────────┐
│ Worker analisis (Python, opsional)                          │
│  PySceneDetect (cut), librosa (beat), OpenCV (gerakan)      │
└─────────────────────────────────────────────────────────────┘
```

## Jalur komunikasi ke editor

Semua sudah tersedia di EffectCraft dan sudah diuji (lihat `EFFECTCRAFT-NOTES.md`):

| Jalur | Dipakai untuk |
| --- | --- |
| `effectcraft-cli mcp --autosave` | Kerja di belakang layar tanpa editor terbuka |
| `effectcraft --control PORT` + `effectcraft-cli mcp --bridge PORT` | Kerja langsung di editor yang terbuka; perubahan tampil realtime |
| `effectcraft-cli render` / `render-frame` | Render penuh, preview per tahap, cek frame |
| `effectcraft-cli script FILE.jsx` | JavaScript dengan model objek ala After Effects |
| `effectcraft-cli info` / `props` / `get` / `set` | Membaca dan mengubah properti secara langsung |

Opsi `--automation-read-root` dan `--automation-write-root` wajib dipakai untuk membatasi folder yang boleh diakses AI.

**Jalur yang dipakai:** layanan Go berbicara lewat **MCP** (`cosmic-cli mcp` dengan read/write root), karena hanya jalur ini yang punya batas akses folder, bisa membaca kondisi proyek di tengah pekerjaan, dan (dalam mode bridge) mengubah proyek di editor yang terbuka tanpa menimpa file di disk. Fase 1 memakai mode headless; Fase 3 beralih ke mode bridge lewat antarmuka `editor.Editor` yang sama. Render akhir sementara tetap lewat `cosmic-cli render`.

## Model AI

- **Analisis video**: model yang menerima video langsung (kandidat: Gemini). Output berupa JSON terstruktur dengan timestamp.
- **Perencana dan eksekutor**: Claude, karena sudah terbukti mengendalikan EffectCraft lewat MCP dengan benar.
- Keputusan final model masih terbuka (lihat ROADMAP).

## Format Edit Plan v1

**Edit Plan** (rencana edit) adalah rencana editan lengkap untuk satu video: potongan mana, efek apa, teks apa, di waktu mana. Edit Plan dihasilkan dari analisis video referensi (atau ditulis tangan di Fase 1). Edit Plan **bukan** pengganti `.ecproj`; penerjemah mengubah Edit Plan menjadi perintah EffectCraft, dan `.ecproj` tetap menjadi sumber kebenaran.

Istilah: **Edit Plan** dipakai di kode, file, dan dokumen (file `*.editplan.json`); di tampilan aplikasi boleh "Rencana Edit". Bukan *preset* (pengaturan satu efek yang dipakai ulang; Edit Plan memakai preset dan efek), bukan *template* (di `VISION.md` itu video referensi, dan EffectCraft punya fitur Templates `.ectemplate`), bukan *EDL* (format file standar industri). Unit di dalamnya disebut **tahap** (*stage*).

Format resminya ada di `cosmic/ai-service/editplan/editplan.schema.json` (JSON Schema draft 2020-12). Contoh lengkap: `cosmic/ai-service/examples/`. Penerjemah dan cara menjalankannya: `cosmic/ai-service/README.md`.

```json
{
  "version": 1,
  "name": "Vertical hook",
  "canvas": { "width": 1080, "height": 1920, "fps": 30 },
  "footage": { "main": { "file": "Footage.mp4" } },
  "music": { "bpm": 128, "beats": [0.47, 0.94, 1.41] },
  "requirements": [ { "kind": "font", "name": "Montserrat Black", "status": "installable" } ],
  "stages": [
    {
      "id": "hook",
      "start": 0.0,
      "end": 1.88,
      "intent": "hook: zoom punch on beat 1, text pops in",
      "locked": false,
      "footage": { "clip": "main", "in": 2.0, "fit": "cover" },
      "effects": [
        { "type": "zoom_punch", "at": 0.47, "scale": 1.15, "duration": 0.25 },
        { "type": "effect", "name": "Glow", "params": { "radius": 20 },
          "keys": [ { "param": "intensity", "at": 0.0, "value": 0 }, { "param": "intensity", "at": 0.47, "value": 2 } ] }
      ],
      "text": [ { "content": "WAIT FOR IT", "at": 0.3, "until": 1.7, "style": "pop", "size": 120 } ],
      "transition_out": { "type": "flash", "duration": 0.15 }
    }
  ]
}
```

Aturan:

- **Waktu.** `start` dan `end` tahap memakai detik komposisi. Semua waktu **di dalam** tahap (`at`, `until`, segmen speed ramp, keyframe efek) adalah detik **sejak awal tahap**, sehingga tahap bisa digeser tanpa menulis ulang isinya. Penerjemah membulatkan semua waktu ke frame, karena editor juga begitu.
- **Footage.** `footage` di tingkat atas memetakan nama klip ke file. Path relatif dihitung dari folder Edit Plan (atau `--footage-dir`). Di tahap, `in` adalah detik klip yang tampil saat tahap mulai, dan `fit` mengatur skala: `cover` (default, layar penuh), `contain` (seluruh klip terlihat), atau `none`.
- **Tahap** tidak boleh tumpang tindih. ID-nya huruf kecil, angka, dan tanda hubung.
- **Penanda tahap di timeline.** Setiap layer yang dibuat penerjemah bernama `<id tahap>/<peran>`: `hook/footage`, `hook/text-1`, `hook/flash-1`, `hook/flash-out`. Editan manual di timeline tetap bisa dipetakan kembali ke tahapnya.
- **Kamus efek** (efek gabungan):

| `type` | Isi | Di editor |
| --- | --- | --- |
| `zoom_punch` | `at`, `scale` (1,15), `duration` (0,25 s) | keyframe scale naik lalu kembali, dengan ease |
| `shake` | `at`, `duration`, `amount` (20 px), `frequency` (12/s), `seed` | keyframe posisi acak tapi deterministik, berakhir di tengah |
| `flash` | `at`, `duration` (0,15 s), `color` | solid layar penuh dengan opacity 0 → 100 → 0 |
| `speed_ramp` | `segments`: `[{at, until, speed}]` | time remapping dengan keyframe di setiap batas segmen |
| `color_grade` | `look` (`warm_film`, `cool_night`, `bleach_bypass`, `teal_orange`, `faded_matte`, `monochrome`), `exposure`, `contrast`, `saturation`, `temperature`, `intensity` | efek Color Grading bawaan |
| `effect` | `name`, `params`, `keys` | **efek editor apa saja lewat namanya**; parameter yang salah ditolak dengan daftar parameter yang benar |

- **Teks:** `style` `pop` (muncul membesar lalu menetap) atau `plain` (fade in).
- **Transisi** (`transition_out`): `cut` (default), `crossfade` (klip berikutnya mulai lebih awal sepanjang durasi transisi dan fade in di atasnya, jadi butuh footage sebelum `in`-nya), `flash` (solid yang puncaknya tepat di perpindahan), `whip` (klip keluar ke kiri dan klip berikutnya masuk dari kanan, dengan Directional Blur). Crossfade dan whip butuh tahap berikutnya yang dimulai tepat di akhir tahap ini. Shake tidak boleh berjalan bersamaan dengan whip, karena keduanya menggerakkan posisi.
- **`locked`** diterima, tapi belum berpengaruh di Fase 1: Edit Plan selalu dibangun menjadi proyek baru. Penerjemah menyampaikan catatan itu, bukan diam-diam mengabaikannya.
- **`music`** dan **`requirements`** dibaca, tapi belum dipakai (audio belum ditaruh di komposisi; kebutuhan diisi di Fase 2).

## Render

- Sementara: `effectcraft-cli render` dipanggil oleh layanan Go.
- Proyek kedua: program render terpisah yang membaca file proyek tanpa editor. Syarat dari sekarang: file proyek harus bisa di-render tanpa aplikasi editor.
