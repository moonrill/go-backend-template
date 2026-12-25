# Roadmap Go Backend Template

**18 Desember 2026 · Acuan `c0ef8b2` · Fase 1 dan 2 selesai secara lokal**

Tujuannya adalah mempermudah pembuatan REST API baru tanpa mengharuskan setiap proyek menjalankan seluruh infrastruktur. Pertahankan modular monolith berbasis fitur, Gin, PostgreSQL, pgx, sqlc, slog, dan dependency injection manual. Ukur manfaat perubahan arsitektur melalui kemudahan menambah modul, pengujian, dan performa jalur yang benar-benar digunakan.

Kotak bertanda centang menunjukkan pekerjaan yang telah diverifikasi secara lokal. Nama berkas, perintah baru, dan pilihan teknologi masih dapat berubah. Sertakan bukti pengujian dan dokumentasi ketika membuka PR.

## Urutan pengerjaan

| Fase | Hasil yang dituju | Ketergantungan |
|---|---|---|
| [1. Arsitektur](#fase-1) | Modul users menjadi contoh yang bisa dipakai ulang | Mulai dengan tes kontrak API |
| [2. Keamanan](#fase-2) | Akses data pengguna dibatasi dan sesi bisa dicabut | Kontrak service, error, dan transaksi fase 1 |
| [3. Pengalaman pengembang](#fase-3) | Proyek dan modul baru dapat dibuat secara konsisten | Pola modul fase 1 dan aturan akses fase 2 |
| [4. Otomasi kualitas](#fase-4) | Setiap PR mendapat pemeriksaan yang dapat diulang | CI dasar bisa dimulai sejak fase 1 |
| [5. Performa](#fase-5) | Biaya query dan batas kapasitas diketahui | Dataset fase 3 dan PostgreSQL terisolasi |
| [6. Fitur opsional](#fase-6) | Tambahan dipilih per kebutuhan produk | Per fitur, tanpa kewajiban menyelesaikan seluruh fase |

**Sebelum API dipublikasikan**, selesaikan kontrol akses fase 2 untuk semua operasi yang menyentuh data terlindungi. Selama tahap pengembangan, batasi CRUD contoh pada lingkungan yang terisolasi. Pengukuran awal dan CI dasar dapat berjalan bersamaan dengan refactor.

## Titik awal

| Sudah tersedia | Pekerjaan berikutnya |
|---|---|
| [Modul users](internal/modules/users) dengan handler, service, repository, DTO, dan tes | Pisahkan tipe sqlc dan HTTP dari service |
| [Respons JSON](internal/shared/httpx/response.go), request ID, batas payload users, validasi JSON ketat | Gunakan pemetaan error yang konsisten di semua modul |
| [PostgreSQL](docs/development.md#database), Redis, MinIO, dan [profil Compose](compose.yaml) opsional | Dokumentasikan kombinasi layanan dan uji startup per profil |
| Health checks, Prometheus, OpenTelemetry, dan [monitoring](docs/operations.md#observability) | Tambahkan metrik yang membantu diagnosis beban aplikasi |
| [Makefile](Makefile), unit test, integration test berbasis environment, [k6](config/k6/loadtest.js) untuk health dan metrics | Jalankan otomatis di CI dan perluas ke endpoint bisnis |

<a id="fase-1"></a>
## Fase 1 — Arsitektur dan kontrak modul

**Hasil:** developer dapat menguji aturan pengguna tanpa menjalankan server Gin atau PostgreSQL. Perubahan internal tetap kompatibel dengan klien yang menggunakan `/api/users`.

**Bukti verifikasi:** [tes kontrak](internal/modules/users/handler_test.go), [tes service](internal/modules/users/service_test.go), [integrasi transaksi](internal/platform/postgres/integration_test.go), dan [benchmark pembacaan](docs/development.md#postgresql-read-benchmark). Pada pengukuran fase 1, median perubahan waktu per operasi dari enam pasangan sampel sebesar −1,24% belum menunjukkan perbedaan yang konsisten. Pagination dan validasi masih lokal karena baru digunakan oleh users. Query SQL tidak berubah sehingga regenerasi sqlc tidak diperlukan. Helper transaksi diuji dengan operasi atomik di database uji. CRUD sederhana tetap memakai pool secara langsung.

### 1.1 Kunci perilaku sebelum refactor

- [x] Catat kontrak lima operasi CRUD di [OpenAPI](docs/openapi.yaml). Bandingkan dengan route dan respons aktual, termasuk filter, sorting, soft delete, dan nilai default.
- [x] Lengkapi tes untuk UUID invalid, JSON berlebih, field asing, body terlalu besar, email duplikat, hasil kosong, dan pengguna yang telah dihapus.
- [x] Rekam status HTTP serta bentuk `data`, `meta`, `error.code`, `error.details`, dan `error.request_id`. Pertahankan status 400 untuk validasi yang ada selama refactor.
- [x] Simpan hasil uji baca berdasarkan ID sebelum dan setelah perubahan dengan lingkungan identik. Catat commit, konfigurasi, dan variasi antarputaran.

### 1.2 Pisahkan domain, transport, dan persistence

- [x] Definisikan `User`, input create/update, filter, dan hasil pagination di file domain yang tidak mengimpor Gin atau sqlc. Pertahankan perbedaan antara nilai PATCH yang tidak dikirim dan nilai eksplisit seperti `false`.
- [x] Pindahkan konversi DTO ke handler dan konversi record sqlc ke adapter PostgreSQL. Biarkan kontrak repository memakai tipe milik modul.
- [x] Pisahkan kontrak di `repository.go` dari implementasi di `postgres.go`. Pertahankan query di [direktori SQL](internal/platform/postgres/queries) dan regenerasi sqlc saat query berubah.
- [x] Pindahkan pemetaan error aplikasi ke lapisan HTTP. Bungkus penyebab untuk log internal dan pastikan detail driver tidak muncul dalam respons.
- [x] Ekstrak pagination atau validasi ke `internal/shared` hanya jika perilakunya dipakai bersama oleh beberapa modul.

### 1.3 Batasi transaksi dan rapikan startup

- [x] Rancang helper transaksi pgx yang meneruskan context dan menyediakan query sqlc terikat transaksi. Gunakan pada operasi yang membutuhkan beberapa perubahan atomik, misalnya rotasi sesi fase 2.
- [x] Uji commit, kegagalan operasi kedua, kegagalan commit, pembatalan context, dan rollback. Pastikan koneksi kembali ke pool. Pertahankan pembacaan sederhana tanpa transaksi eksplisit tambahan.
- [x] Pisahkan perakitan dependency dari konfigurasi router di [server.go](internal/server/server.go). Tetapkan kepemilikan resource antara `cmd/api`, bootstrap aplikasi, dan server agar shutdown hanya menutup setiap resource sekali.
- [x] Perbarui [panduan arsitektur](docs/development.md#architecture) dengan contoh alur request dan penempatan file untuk satu modul baru.

**Kriteria selesai:** tes kontrak lulus tanpa perubahan respons yang tidak direncanakan. Service users bisa diuji dengan repository palsu tanpa tipe `sqlc` atau `httpx`. API tetap bisa berjalan tanpa database dan hanya mendaftarkan route users jika database tersedia.

<a id="fase-2"></a>
## Fase 2 — Autentikasi, otorisasi, dan keamanan

**Hasil:** identitas pengguna, akses per resource, dan pencabutan sesi memiliki aturan eksplisit. Modul auth tetap opsional untuk proyek yang tidak menyimpan akun.

**Bukti verifikasi:** [panduan autentikasi dan matriks akses](docs/features.md#authentication-and-authorization), [tes integrasi PostgreSQL](internal/modules/auth/integration_test.go), [tes log dan trace](internal/modules/auth/handler_test.go), serta [tes pembatasan HTTP](internal/middleware/boundary_test.go). Pengiriman email menggunakan adapter palsu saat pengujian. Pengiriman nyata dapat diaktifkan melalui adapter email opsional fase 6.

### 2.1 Tetapkan kebijakan sebelum menambah endpoint

- [x] Buat matriks akses untuk anonim, `user`, dan `admin` pada setiap operasi. Pisahkan akses profil sendiri dari pengelolaan seluruh pengguna.
- [x] Tentukan perilaku saat auth dimatikan. Usulan untuk production adalah menonaktifkan route terlindungi atau menolak startup jika route tersebut masih terpasang tanpa kebijakan akses.
- [x] Pisahkan DTO registrasi publik dari pembuatan akun oleh admin. Tolak pengaturan `role` dan `is_active` melalui registrasi atau pembaruan profil biasa.
- [x] Dokumentasikan cara membuat admin pertama, memigrasikan akun lama tanpa password, dan menangani akun nonaktif atau terhapus.

### 2.2 Implementasikan siklus hidup akun dan sesi

- [x] Rancang migration untuk kredensial dan sesi berikut indeks, kedaluwarsa, dan status pencabutan. Uji upgrade dari schema users saat ini dan rencana pemulihan bila migrasi gagal.
- [x] Tambahkan register, login, profil sendiri, refresh, logout, logout semua perangkat, dan perubahan password. Pilih parameter hashing berdasarkan pengukuran biaya pada mesin target.
- [x] Evaluasi JWT berumur pendek dan refresh token acak yang disimpan dalam bentuk hash. Dokumentasikan masa berlaku, rotasi kunci, dan batas waktu sampai pencabutan efektif.
- [x] Rotasi refresh token secara atomik. Uji dua refresh paralel, token lama yang dipakai ulang, sesi kedaluwarsa, logout, serta perubahan role saat sesi masih aktif.
- [x] Tentukan alur verifikasi email dan reset password dengan token sekali pakai. Gunakan pengirim palsu untuk tes dan aktifkan pengiriman nyata hanya jika adapter email tersedia.
- [x] Selaraskan DTO, Swagger, dan OpenAPI. Uji pembuatan akun oleh admin dengan password opsional, rollback kredensial, login, dan status verifikasi email pada profil, detail, serta daftar pengguna.

### 2.3 Lindungi batas HTTP

- [x] Terapkan pemeriksaan identitas di middleware dan izin kepemilikan di service. Uji pengguna A yang mencoba membaca, mengubah, atau menghapus akun B.
- [x] Tambahkan pembatasan login dan request. Dokumentasikan batas per instance, opsi Redis untuk beberapa replika, perilaku saat Redis gagal, dan respons 429.
- [x] Tinjau CORS, trusted proxies, batas body, timeout query, akses Swagger dan metrics. Bila menggunakan cookie, tentukan atribut cookie dan perlindungan CSRF untuk operasi yang mengubah data.
- [x] Uji bahwa log, trace, dan pesan error tidak memuat password, token, atau cookie. Perbarui [panduan keamanan](docs/features.md#security-baseline), konfigurasi contoh, dan spesifikasi API.

**Kriteria selesai:** tes positif dan negatif mencakup setiap baris matriks akses. Pengguna biasa tidak bisa menaikkan hak sendiri. Sesi yang dicabut tidak bisa diperbarui. Konfigurasi production yang tidak aman terdeteksi sebelum melayani request terlindungi.

- [x] Satukan schema akhir dalam dua migration awal per modul, [users](migrations/000001_create_users.up.sql) dan [auth](migrations/000002_create_auth.up.sql). Verifikasi kesetaraan schema, rollback, dan pemasangan ulang di PostgreSQL.

### 2.4 Siklus hidup sesi dan autentikasi opsional

- [x] P0 — Bersihkan sesi dan token kedaluwarsa secara bertahap, terapkan retensi sesi yang dicabut dan simpan waktu sesi.
- [x] P1 — Batasi sesi aktif, tampilkan perangkat, cabut sesi tertentu atau perangkat lain, atur durasi, pindahkan verifikasi ke users dan ukur hasil pembersihan.
- [x] P2 opsional — Sediakan Redis, sliding expiration, validasi hybrid, login dan penautan Google/GitHub, serta TOTP. Lihat [konfigurasi dan batasan](docs/features.md#authentication-and-authorization).

<a id="fase-3"></a>
## Fase 3 — Pengalaman pengembang

**Hasil:** developer dapat memulai proyek baru dan menambah fitur tanpa menyalin modul users secara manual.

### 3.1 Inisialisasi proyek

- [x] Sediakan tool Go untuk mengganti module path, internal imports, dan nama aplikasi. Tampilkan daftar perubahan melalui mode `--dry-run` sebelum penulisan.
- [x] Buat konfigurasi lokal dari `.env.example` hanya jika belum ada. Jangan menyalin secret atau menimpa konfigurasi pengguna.
- [x] Uji pada salinan bersih di Windows dan Linux, termasuk path berspasi, nama modul tidak valid, serta eksekusi kedua pada proyek yang sudah diinisialisasi.

### 3.2 Generator dan contoh relasi

- [x] Buat generator berbasis `text/template` untuk entity, DTO, handler, service, kontrak repository, adapter, dan tes minimal. Sediakan pilihan membuat query dan migration.
- [x] Validasi nama package dan benturan file atau nomor migration sebelum menulis. Tampilkan langkah registrasi route dan izin yang masih memerlukan keputusan developer.
- [x] Gunakan contoh `projects` milik user untuk menguji foreign key, daftar per pemilik, aturan akses, dan perilaku saat pemilik dihapus. Tempatkan contoh sebagai fixture bila tidak diperlukan dalam aplikasi bawaan.
- [x] Tambahkan seed deterministik untuk pengembangan dan benchmark. Pisahkan data uji dari migration produksi dan tolak target yang tidak ditandai sebagai database uji.

### 3.3 Perintah dan profil pengembangan

- [x] Pertahankan target Makefile saat ini. Tambahkan perintah untuk init, generator, seed, hot reload opsional, lint, integration test, dan benchmark. Sertakan padanan langsung tanpa Make untuk Windows.
- [x] Dokumentasikan penggunaan satu `compose.yaml` untuk API minimal dan profil opsional `postgres`, `redis`, `minio` dan `monitoring`.
- [x] Selaraskan flag aplikasi dengan profil Compose. Uji liveness, readiness, serta ketersediaan route untuk tiap kombinasi dan ketika satu layanan aktif gagal.
- [x] Tambahkan panduan pembuatan modul, regenerasi sqlc dan Swagger, serta diagnosis kegagalan startup ke [panduan awal](docs/getting-started.md#getting-started).

**Kriteria selesai:** dari salinan bersih, developer dapat mengganti nama proyek, menjalankan API minimal, membuat modul contoh, menjalankan migrasi di database uji, dan meluluskan tes tanpa mengubah file hasil generate secara manual.

**Verifikasi Fase 3**

- Salinan bersih Windows (sqlc) dan Linux (pgx) dengan path berspasi lulus init, pembuatan [modul projects](docs/development.md#creating-a-module), tes PostgreSQL, rollback, vet dan build. Modul contoh hanya dibuat di salinan uji. [Seed dan benchmark](docs/development.md#testing) memakai data deterministik.
- [Panduan Compose](docs/getting-started.md#local-compose-setups) memakai satu `compose.yaml`. Pilih layanan lewat profil, atur koneksi API di `.env` dan jalankan migrasi manual agar startup tidak mengubah schema. Pada pengujian sebelumnya, liveness tetap 200 dan readiness menjadi 503 saat satu dependency aktif dihentikan. MinIO memakai `MINIO_IMAGE` alternatif. Monitoring hanya diuji konfigurasinya.

<a id="fase-4"></a>
## Fase 4 — Pengujian otomatis dan CI

**Hasil:** setiap PR menunjukkan pemeriksaan yang lulus, gagal, atau dilewati. Developer dapat mengulang kegagalan dengan perintah lokal.

### 4.1 Pemeriksaan dasar per PR

- [ ] Buat workflow GitHub Actions dengan versi Go sesuai `go.mod`. Jalankan pemeriksaan format tanpa menulis perubahan, `go vet ./...`, `go test ./...`, dan `go build ./...`.
- [ ] Tambahkan golangci-lint dengan versi dan aturan yang terdokumentasi. Pisahkan temuan lama dari pelanggaran baru bila adopsi dilakukan bertahap.
- [ ] Jalankan race detector pada runner yang mendukungnya. Publikasikan coverage per package dan tinjau cabang kritis seperti rollback serta penolakan akses sebelum menentukan ambang.
- [ ] Jalankan generator sqlc dan Swagger dengan versi yang sama seperti lokal. Periksa selisih hasil generate dan tetapkan hubungan antara `docs/openapi.yaml` dan artefak Swagger agar kontrak tidak menyimpang.

### 4.2 Integrasi dan pengujian menyeluruh

- [ ] Sediakan PostgreSQL, Redis, dan MinIO terisolasi di job integrasi. Gunakan variabel `TEST_DATABASE_URL`, `TEST_REDIS_URL`, dan `TEST_MINIO_*` yang sudah dibaca tes.
- [ ] Bedakan tes yang boleh dilewati saat development lokal dari tes wajib CI. Gagalkan job jika layanan wajib tidak tersedia atau kelompok tes yang ditargetkan tidak dijalankan.
- [ ] Uji migration pada database kosong dan versi sebelumnya, termasuk pemulihan pada database sekali pakai. Uji alur register → login → akses profil → refresh → logout melalui HTTP.
- [ ] Tambahkan tes generator pada direktori sementara dan fuzz test terbatas untuk parser input. Verifikasi build image Docker, startup, health check, dan graceful shutdown.

### 4.3 Keamanan dependency dan rilis

- [ ] Tambahkan `govulncheck`, pemeriksaan dependency terjadwal, dan Dependabot. Catat cara menilai temuan dan alasan setiap pengecualian beserta tanggal tinjau ulang.
- [ ] Batasi izin workflow sesuai job. Pisahkan validasi PR dari publikasi artefak. Tambahkan alur rilis berbasis tag hanya bila distribusi image memang diperlukan.
- [ ] Perbarui [panduan kontribusi](CONTRIBUTING.md) dan [panduan pengujian](docs/development.md#testing) dengan perintah, prasyarat, dan contoh reproduksi kegagalan.

**Kriteria selesai:** PR uji yang sengaja merusak format, query hasil generate, atau koneksi database uji gagal pada job yang sesuai. PR bersih lulus tanpa menggunakan kredensial atau data produksi.

<a id="fase-5"></a>
## Fase 5 — Performa dan skalabilitas

**Hasil:** setiap optimasi memiliki pengukuran sebelum dan sesudah serta bukti bahwa hasil query tetap benar.

### 5.1 Tetapkan acuan yang dapat diulang

Benchmark lokal sebelumnya pada `c0ef8b2` menggunakan adapter HTTP khusus, 100.000 user, pool 16 koneksi, PostgreSQL 17.4, dan 32 klien. Median Moonrill mencapai 38.578 respons valid/detik dengan p95 sekitar 1,95 ms. Pengukuran singkat itu melewati middleware aplikasi dan autentikasi. Gunakan sebagai konteks historis saja. Tetapkan acuan baru untuk endpoint aplikasi lengkap.

- [x] Pisahkan skenario health, baca satu user, list 20/100 item, pencarian, create, update, soft delete, request terautentikasi, serta campuran baca/tulis. Uji cache hit dan miss hanya jika cache dipakai.
- [x] Gunakan seed dan distribusi data yang sama antarversi. Siapkan ulang dataset setelah skenario tulis dan verifikasi status, isi respons, serta perubahan data.
- [x] Mulai dengan 1 dan 32 klien, lalu naikkan beban bertahap di lingkungan lokal. Rekam warm-up, durasi, jumlah putaran, konfigurasi pool, mesin, versi Go, commit, dan status telemetry.
- [x] Laporkan RPS valid, error rate, p50/p95/p99, variasi antarputaran, CPU, memori, alokasi, GC, goroutine, waktu query, dan waktu tunggu pool. Pisahkan hasil lokal dari hasil runner khusus.
- [x] Tentukan anggaran regresi setelah variasi normal terukur. Jangan menjadikan satu hasil tertinggi atau target health check sebagai syarat kelulusan seluruh endpoint.

- [ ] Ulangi pengukuran sampai titik jenuh di mesin khusus tanpa beban lain.

### 5.2 Optimalkan daftar pengguna berdasarkan bukti

- [x] Ukur `CountUsers` dan `ListUsers` secara terpisah untuk halaman awal dan dalam, filter selektif, hasil kosong, serta pencarian substring. Simpan rencana `EXPLAIN (ANALYZE, BUFFERS)` pada data uji.
- [x] Evaluasi `include_total=false` agar klien dapat melewati COUNT. Tetapkan representasi metadata ketika total tidak dihitung dan pertahankan kontrak default.
- [x] Tambahkan cursor pagination jika hasil ukur mendukungnya. Gunakan urutan stabil dengan ID sebagai pembeda, validasi kombinasi cursor/filter, dan uji nilai sort kembar serta perubahan data antarhalaman.
- [x] Bandingkan pencarian saat ini dengan indeks trigram bila relevan. Catat perubahan latency, ukuran indeks, dan biaya insert/update sebelum memilih migration.

### 5.3 Diagnosis dan uji ketahanan

- [x] Lengkapi dashboard dengan waktu tunggu pool, query lambat, dan error per route. Pertahankan label metrik terbatas dan korelasi log dengan trace ID.
- [x] Sediakan profiling opsional pada listener internal yang dibatasi. Uji beban panjang, pembatalan request, pool penuh, layanan lambat, dan pemulihan setelah beban turun.
- [x] Simpan skrip, ringkasan hasil, dan cara reproduksi. Jalankan smoke test lokal terpisah dari stress test.
- [ ] Otomatiskan smoke test pada PR jika stabil ketika CI fase 4 diaktifkan.

**Verifikasi lokal** — [Hasil dan reproduksi](docs/operations.md#pagination-and-local-benchmarks) mencakup 100.000 pengguna, perbandingan COUNT, OFFSET dan cursor, serta uji 60 detik. Pengujian memakai Docker lokal karena fase 4 ditunda. Indeks trigram tidak ditambahkan karena biaya tulis meningkat dan rencana pencarian bervariasi.

**Kriteria selesai:** tersedia baseline untuk jalur baca, tulis, dan autentikasi. Setiap perubahan query menyertakan perbandingan hasil, biaya, dan uji kompatibilitas. Bila tidak ada manfaat terukur, dokumentasikan keputusan mempertahankan implementasi awal.

<a id="fase-6"></a>
## Fase 6 — Fitur lanjutan sesuai kebutuhan

**Hasil:** setiap fitur dapat diaktifkan sendiri tanpa menambah layanan wajib bagi pengguna profil minimal. Pilih satu kebutuhan produk, tetapkan kondisi gagal dan cara menonaktifkannya, kemudian uji sebelum memilih fitur berikutnya.

| Fitur | Kapan dibutuhkan | Bukti yang diharapkan |
|---|---|---|
| Worker dan antrean | Pekerjaan lama menghambat HTTP | Pekerjaan dapat diulang tanpa efek ganda |
| Email | Verifikasi akun atau pemulihan password | Pengiriman gagal dapat dicoba ulang dan token kedaluwarsa ditolak |
| Upload file | Aplikasi menerima berkas pengguna | Akses objek diperiksa dan unggahan gagal dibersihkan |
| Idempotency | Klien mengulangi operasi tulis yang sensitif | Dua request bersamaan tidak menggandakan hasil |
| Audit log | Perubahan sensitif perlu ditelusuri | Aktor, aksi, waktu, dan hasil dapat dicari tanpa secret |
| Webhook | Sistem eksternal membutuhkan pemberitahuan | Pengiriman dapat diverifikasi, diulang, dan ditelusuri |
| Broker atau gRPC | Ada konsumen kedua dengan kebutuhan transport nyata | Adapter berbeda menjalankan aturan bisnis yang sama |

**Status P0 dan P1** — Selesai, nonaktif secara default. Lihat [panduan fitur](docs/features.md#optional-features), [tes API](internal/server/features_test.go) dan [tes email](internal/platform/mailer/mailer_test.go). Bagian 6.3 ditunda.

### 6.1 Pekerjaan asinkron dan email

- [x] Jika dibutuhkan, pisahkan `cmd/worker` dari `cmd/api`. Bandingkan opsi antrean berdasarkan kebutuhan durabilitas, urutan, dan infrastruktur yang sudah tersedia.
- [x] Tentukan batas retry, backoff, timeout, penanganan pekerjaan gagal permanen, dan shutdown. Uji worker berhenti di tengah pekerjaan serta pengiriman ulang pesan yang sama.
- [x] Hubungkan adapter email dengan modul auth. Pastikan pengiriman ulang tidak memperpanjang validitas token lama secara tidak sengaja dan isi sensitif tidak muncul di log.

### 6.2 Penyimpanan dan konsistensi operasi

- [x] Gunakan [adapter MinIO yang ada](internal/platform/storage/minio) untuk modul files. Batasi tipe dan ukuran file, periksa kepemilikan, tetapkan masa berlaku URL, dan bersihkan objek tanpa metadata.
- [x] Untuk operasi sensitif, tentukan cakupan idempotency key per aktor dan operasi, masa simpan, serta respons untuk key sama dengan payload berbeda. Uji request paralel.
- [x] Tetapkan aturan akses dan retensi audit log. Catat perubahan role, pencabutan sesi, dan operasi admin tanpa menyalin seluruh payload.

### 6.3 Integrasi eksternal

- [ ] Untuk webhook, tetapkan ID event, tanda tangan, batas waktu, kebijakan tujuan, retry, dan riwayat pengiriman. Evaluasi transactional outbox bila perubahan database dan publikasi event perlu konsisten.
- [ ] Pilih satu broker atau adapter gRPC berdasarkan kebutuhan konsumen. Dokumentasikan versi kontrak, kompatibilitas, observability, dan beban operasional.
- [ ] Uji adapter dengan service yang sama seperti REST. Verifikasi error, izin, pembatalan context, dan perilaku ketika layanan eksternal tidak tersedia.

**Kriteria selesai per fitur:** profil minimal tetap lulus tes tanpa dependency baru yang aktif. Fitur terpilih memiliki konfigurasi contoh, tes kegagalan, panduan pemulihan, dan cara menonaktifkannya. Fitur yang belum dibutuhkan tetap terbuka.

## Cara menutup pekerjaan

1. Pilih satu kelompok tugas yang dapat ditinjau dalam satu PR. Cantumkan nomor bagian, perubahan kontrak, dan risiko migrasi.
2. Lampirkan hasil tes yang relevan, termasuk skenario gagal. Jelaskan perubahan pada endpoint, konfigurasi, atau dependency opsional.
3. Perbarui dokumentasi bersama perubahan kode. Sertakan cara rollback untuk migrasi atau perubahan perilaku yang berisiko.
4. Centang hanya pekerjaan yang telah diverifikasi. Jika keputusan berubah, catat alasan dan tautan PR agar pembaca dapat menelusuri riwayatnya.
