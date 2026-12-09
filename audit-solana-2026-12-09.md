# Audit entry Solana, 9 Desember 2026

Periode pasar 8 Desember pukul 14.00.10 sampai 9 Desember pukul 14.00.10 WIB. Ada 353 mint unik dari daftar trending Jupiter 5 menit dan 24 jam, profil dan boost DEX Screener, serta arsip Moonarch. DEX Screener mengembalikan pair untuk 337 mint. Untuk setiap mint saya memilih pool dengan likuiditas USD terbesar di antara hasil yang dikembalikan. Sebanyak 32 mint naik minimal 50% dalam 24 jam dan memiliki likuiditas minimal US$20.000 saat pengambilan data. Tabel memuat 12 gainer tertinggi dari sampel tersebut. Pemilihan berdasarkan kenaikan yang sudah terjadi membuat sampel ini cocok untuk menyelidiki keterlambatan. Pengujian P&L memakai seluruh universe screen pada jendela uji. [API DEX Screener](https://docs.dexscreener.com/api/reference)

## Lima menit sebelum lonjakan

Untuk setiap pool saya mencari candle 5 menit tertutup pertama dalam periode tersebut yang naik setidaknya 20% dari open ke close dan didahului candle 5 menit penuh yang berurutan sejak pool dibuat. Alamat mint dasar dicocokkan pada kedua sumber. Waktu lonjakan adalah pembukaan candle yang naik. Harga dan volume sinyal berasal dari candle sebelumnya. Kolom penemuan dan pemeriksaan menunjukkan selisih terhadap waktu lonjakan. Semua volume dalam USD. [Dokumentasi candle pool](https://docs.coingecko.com/reference/pool-ohlcv-contract-address)

| Pool | 24 jam | Awal lonjakan (tgl, WIB) | 5 menit sebelumnya | Volume sebelumnya | Lonjakan 5 menit | Pool ditemukan | Pemeriksaan pertama |
|---|---:|---|---:|---:|---:|---|---|
| [AU79](https://dexscreener.com/solana/BBnUJ2jngcbE3KVsNCW7NXWBFTMQvC59DesLvTtH5TRi) | +3.010.619% | — | — | — | — | Di luar arsip | Di luar arsip |
| [bullieve](https://dexscreener.com/solana/4AGiUvD6Wn2kbZNwFJvAaZHj4k5G1jstSfycrU1PocJX) | +4.349% | 09 06:20 | -26,2% | 17.055 | +24,6% | 5 jam 42 mnt 39 dtk setelah | 5 jam 50 mnt 45 dtk setelah |
| [UEI](https://dexscreener.com/solana/ChnkwCm9vQZwNJgaYV4eQM95rn3PFFEa26CCHq8i9o2T) | +1.322% | 09 05:00 | +7,3% | 145.423 | +27,3% | 29 mnt 56 dtk setelah | 31 mnt 9 dtk setelah |
| [ForeFork](https://dexscreener.com/solana/F3gmBo1cUAXfHUCVeik1mnVUKviYGfrhYcCHKrgvadUm) | +842% | 09 12:50 | +21,1% | 9.776 | +86,9% | 26 mnt 14 dtk setelah | 26 mnt 22 dtk setelah |
| [ALM](https://dexscreener.com/solana/HCJQeigNKtXYAhtaTUnBQVdhePZcJ923xT1yijvhFVad) | +827% | 09 04:55 | +0,4% | 164.062 | +21,4% | 16 mnt 9 dtk sebelum | 15 mnt 26 dtk sebelum |
| [SATS](https://dexscreener.com/solana/2tUdX36xs36grMVtJFS7m9KwmK3SDpqfZaPTDmbnwg4Q) | +565% | 08 14:50 | +4,0% | 173 | +21,4% | 8 jam 30 mnt 33 dtk setelah | 8 jam 30 mnt 45 dtk setelah |
| [URANUS](https://dexscreener.com/solana/4U33wkMUtZDi8WV4ziQ4EkbYAfxJKUchbM8eX4ovZs8y) | +551% | 08 18:00 | +3,9% | 37.141 | +23,6% | 1 mnt 7 dtk setelah | 1 mnt 28 dtk setelah |
| [SATOSHIT](https://dexscreener.com/solana/4AKnxLE1fduYEzRyqfirUWPQSFMNvy2zahJJzXCNxEr2) | +536% | 08 20:15 | -29,6% | 10.623 | +25,5% | 2 jam 21 mnt 21 dtk setelah | 2 jam 21 mnt 59 dtk setelah |
| [RUMORS](https://dexscreener.com/solana/FktzPPXejbQLNhbBQdqJyJbhmwMmcykzzMuLBpk5X7Gb) | +405% | 09 04:55 | +118,7% | 103.469 | +43,5% | 1 mnt 8 dtk sebelum | 19 mnt 9 dtk setelah |
| [ETCHY](https://dexscreener.com/solana/A25Q1nbXAcHa7Ti6s1NnFDSwhKnP1rJrEohRS6aBwGcX) | +339% | — | — | — | — | 09 12:47:30 | 09 12:48:12 |
| [BITCAT](https://dexscreener.com/solana/SwXRqtT7AwkwfVJSrHKcXXbeHY8GX9J89Ciqyb2aSp8) | +291% | 09 06:00 | -3,9% | 25.831 | +28,3% | 5 jam 57 mnt 19 dtk setelah | 5 jam 59 mnt 15 dtk setelah |
| [jim](https://dexscreener.com/solana/k4APcjJyJp8s7FCBxifaf4kGhHT9R3SGZTjiDga4EAj) | +233% | 09 01:45 | +22,8% | 33.862 | +101,4% | 2 mnt 31 dtk setelah | 2 mnt 51 dtk setelah |

AU79 dan ETCHY masing-masing memiliki 22 dan 60 candle yang tersedia. Keduanya tidak menghasilkan peristiwa yang memenuhi definisi di atas. Untuk dua baris itu, waktu penemuan dan pemeriksaan, jika ada, ditampilkan sebagai waktu absolut.

Pada 10 peristiwa terukur, delapan pool masuk arsip setelah lonjakan dimulai. RUMORS telah masuk 68 detik sebelumnya dan pemeriksaan pertamanya selesai 19 menit 9 detik setelah awal lonjakan. Pemeriksaan ALM terakhir sebelum kejadian sudah berumur 15 menit 26 detik. Saat itu Shield mencatat LP yang bisa ditebus, konsentrasi holder, dampak harga 208 bps dan biaya pulang-pergi 219 bps. Tidak ada screen pada lima menit tepat sebelum salah satu dari sepuluh peristiwa. Karena itu fill dan P&L entry sebelum lonjakan tersebut tidak bisa direkonstruksi dengan quote Moonarch.

## Perubahan dan uji setelah biaya

Scanner membaca daftar pool Solana baru dari GeckoTerminal setiap menit, mencocokkan alamat PumpSwap di DEX Screener, dan mencoba lagi jika pair belum terindeks. Satu dari setiap delapan giliran pemeriksaan memprioritaskan peluncuran baru. Dalam satu uji pembacaan API publik, scanner mencocokkan pool UBF pada usia 67 detik. Pool dibuat pukul 14.16.33 WIB. Saat database scanner sebelumnya diperiksa pukul 14.21.28 WIB, pool itu belum masuk arsip. Dalam pengamatan ini jalur baru menemukan pool setidaknya 3 menit 48 detik lebih awal. Uji ini mengukur waktu penemuan satu pool. [Pool UBF](https://dexscreener.com/solana/onPHLq52jtPGn5htY4rJkhsArLEumdicX9DTDbHZ6qE)

Pada usia 5 sampai kurang dari 30 menit, jalur paper menerima calon sampel jika pembelian lebih banyak daripada penjualan, ada transaksi di kedua sisi, kenaikan lima menit melampaui biaya quote pulang-pergi ditambah dua fee, dan dampak per sisi maksimal 50 bps. Biaya diperiksa kembali pada quote terbaru untuk ukuran order akun. Pemeriksaan keamanan serta quote beli dan jual balik terhubung tetap menjadi syarat. Untuk BUY AR-S2, jalur baru memerlukan minimal 20 hasil pelatihan dan delapan hasil kalibrasi terdahulu, masing-masing dari sedikitnya tiga mint. Semua hasil kalibrasi yang cukup umur harus teramati dan agregatnya positif, termasuk saat setiap mint diberi bobot sama. Model juga harus memenuhi syarat risiko dan memprediksi hasil bersih positif.

Replay memakai probe 1 USDC per entry, penerimaan minimum pada quote jual, fee simulasi 0,001 USDC per sisi, dan horizon maksimum 180 detik. Model dibekukan sebelum holdout. Kedua versi memakai screen, batas waktu dan quote yang sama. Arsip pelatihan dan holdout memakai batas screen 17120 dan quote 88931. Perpanjangan uji memakai batas screen 17281 dan quote 89589. Screen 195 detik terakhir sebelum batas pasar dikeluarkan dari uji perpanjangan agar semua jadwal exit sempat teramati. Antrean discovery historis tidak dapat diputar ulang menggunakan daftar peluncuran baru karena respons daftar tersebut belum diarsipkan pada periode ini.

| Perbandingan | Screen | BUY atau transaksi | P&L bersih (USDC) |
|---|---:|---:|---:|
| Holdout 9 Des 09.35–13.25 WIB, lama → baru | 389 | 0 → 0 BUY | 0 → 0 |
| Perpanjangan 13.28–13.56 WIB, lama → baru | 145 | 0 → 0 BUY | 0 → 0 |
| Sinyal AR-S2 yang terekam dalam 24 jam, replay mikro | 5.721 | 5 transaksi, 2 untung | −0,008989 |
| Pembanding momentum dan biaya pada arsip yang sama | 5.721 | 12 sinyal, 11 transaksi, 2 untung | −0,109500 |

Pada holdout, 35 screen memenuhi gerbang awal. Sebanyak 30 melampaui batas dampak 50 bps dan lima menghasilkan keputusan risiko atau keunggulan yang tidak mencukupi. Pada perpanjangan, pembagiannya tujuh dan satu. Dalam 24 jam ada 19 screen PumpSwap berusia 5 sampai kurang dari 30 menit. Sebanyak 18 melampaui 50 bps. Satu sisanya, SATOSHI, memiliki dampak 38 bps dan temuan Shield `POOL_VARIANT`. Hasilnya nol sampel entry awal yang bisa dieksekusi dari bukti lama.

Pembanding membeli pada screen terverifikasi yang memenuhi gerbang entry, dengan ketimpangan jumlah transaksi 5 menit positif, dampak paling tinggi 50 bps, serta kenaikan 5 menit melampaui biaya quote ditambah dua fee. Simulator menerapkan deduplikasi sinyal, batas posisi, dan jeda setelah rugi.

Secara terpisah, buku akun PAPER mencatat dua posisi CLAUDIA dari strategi sebelumnya dengan hasil bersih gabungan +0,067404 USDC. Dua posisi yang sama di akun SHADOW dihitung terpisah. Buku akun menggunakan ukuran dan exit adaptif, sedangkan tabel replay menggunakan probe tetap 1 USDC dan horizon 180 detik.

Saat audit pukul 14.00 WIB selesai, perubahan masih berada di workspace lokal.

## Pemeriksaan lanjutan atas BUY dan keterlambatan prediksi

Pada screen CLAUDIA nomor 17327, 9 Desember pukul 14.13.12 WIB, model yang tersedia saat itu menghasilkan BUY. Akun PAPER tidak mencatat keputusan untuk screen tersebut. PostgreSQL pada saat itu tidak menyimpan waktu commit prediksi. Urutan transaksi penulisan menunjukkan prediksi masuk setelah quote observer bertimestamp 14.18.13 WIB. Jeda minimal lima menit melampaui masa berlaku screen 90 detik. Layanan riset yang berjalan saat kejadian memproses pelatihan dan inferensi secara berurutan. Dalam replay baca-saja, pengambilan 80 screen dan inferensi memakai artefak asli menghasilkan BUY yang sama dalam 1,58 detik.

Pada holdout lama, ambang bawaan uji paper berasal dari 55 observasi kalibrasi. Enam observasi dari empat mint memenuhi gerbang entry. Percobaan memakai skor terakhir tiap mint yang memenuhi syarat saat tersedia kurang dari tiga pembanding terbaru. Harga dan volume beli bersih satu jam harus naik, dan kenaikan lima menit harus melampaui biaya pulang-pergi termasuk dua fee. Dampak maksimum tetap 50 bps. Kedua versi diuji dengan modal, ukuran order, waktu dan quote yang sama.

| Periode uji, WIB | Screen | Standar, transaksi dan P&L bersih | Percobaan, transaksi dan P&L bersih |
|---|---:|---:|---:|
| Holdout lama, 09.35–13.25 | 389 | 0 / 0 USDC | 1 / −0,005618 USDC |
| Perpanjangan lama, 13.28–13.56 | 145 | 0 / 0 USDC | 0 / 0 USDC |
| Data baru setelah pukul 14.00 | 73 | 1 / −0,012062 USDC | 1 / −0,012062 USDC |

Untuk periode baru, 82 screen sampai nomor 17363 dan quote sampai nomor 90170 dibekukan pada 14.26.48 WIB. Sebanyak 73 screen memiliki waktu cukup untuk horizon exit. Transaksi pada kedua versi berasal dari sinyal CLAUDIA yang sama. Periode ini menggunakan model yang sudah dibekukan sebelum holdout lama. Dua periode pertama sudah pernah diperiksa dan dipakai untuk diagnosis.

Layanan riset PAPER lokal diperbarui pada 14.38.32 WIB. Inferensi berjalan selama pelatihan dan prediksi baru mencatat waktu penulisan database. Aturan pembanding baru dapat diuji dengan opsi `--entry-reference-trial` dan tetap nonaktif pada layanan yang berjalan. Perubahan prioritas antrean BUY di API sudah diuji di workspace. API lama masih menjalankan uji kontinuitas.

Pada 14.40.19 WIB, kelima screen baru yang berusia minimal lima detik telah mendapat prediksi dari model yang tersedia saat screen dibuat. Median waktu dari screen hingga prediksi tersimpan adalah 3,29 detik dan maksimum 4,00 detik. Kelimanya masih berada dalam jendela entry 90 detik. Jumlah BUY pada lima screen tersebut adalah nol.

## Pool oi di VPS produksi

Pool PumpSwap oi dibuat pukul 16.47.54 WIB. Moonarch menemukannya 39 detik kemudian pada kenaikan 181%, dengan likuiditas US$18.659,24 dan enam pembelian serta dua penjualan. Pada 16.49.28 WIB, pembacaan berikutnya mencatat kenaikan 283%, likuiditas US$21.862,37, 328 pembelian dan 109 penjualan. Pool ini belum memiliki riwayat lima menit sebelum lonjakan. Candle pukul 16.49 WIB dibuka pada US$0,00019208 dan ditutup pada US$0,00000528, turun sekitar 97,25%. Harga penutupan tersebut baru diketahui setelah menit berakhir. [Pool oi](https://dexscreener.com/solana/FJ76peyCUuBmnNpYxv4d3ShMengScmd71meDvcht37RE) · [Candle satu menit GeckoTerminal](https://api.geckoterminal.com/api/v2/networks/solana/pools/FJ76peyCUuBmnNpYxv4d3ShMengScmd71meDvcht37RE/ohlcv/minute?aggregate=1&limit=100&currency=usd&before_timestamp=1796810400)

Screen produksi 15938 selesai pukul 16.49.41 WIB. AR-Shield v6 mencatat `POOL_IDENTITY` karena urutan mint di PumpSwap terbalik terhadap tampilan DEX Screener. Pembacaan itu melewatkan kedua vault. Replay v7 mengenali kedua mint, menandai bukti vault yang kosong dan tetap menghasilkan BLOCK. Saat keputusan dibuat, Jupiter melaporkan porsi volume beli organik sekitar 0,000172% dan dampak harga absolut 10.000 bps. Pada probe 1 USDC, penerimaan minimum quote jual balik adalah 0,991711 USDC. Setelah dua fee simulasi masing-masing 0,001 USDC, hasil pulang-pergi pada batas quote adalah −0,010289 USDC. Akun tidak membuka posisi oi.

## Exit anti-rug pada posisi yang sudah terbuka

Arsip lokal memuat 58 penutupan di PAPER dan SHADOW. Tujuh penutupan beralasan `SECURITY_GATE`. Hitungan ini mencakup posisi yang berjalan bersamaan di dua buku simulasi. Pada 9 Desember, screen CLAUDIA pukul 17.22.28 WIB mencatat bukti aktivitas yang belum terurai, cakupan holder, pembelian organik rendah, dan dampak harga. Posisi PAPER ditutup pukul 17.22.29 WIB dengan hasil bersih +0,085868 USDC. Pada ABR tanggal 8 Desember, screen pukul 03.21.50 WIB diikuti penutupan PAPER pukul 03.21.57 WIB dengan hasil bersih −0,006054 USDC. Ketujuh posisi tidak memiliki screen lanjutan untuk pool yang sama dalam lima menit setelah penutupan. Bukti ini menunjukkan simulasi dapat menjual saat ada peringatan, tetapi belum menetapkan bahwa rugpull kemudian terjadi atau transaksi mainnet akan terisi pada harga simulasi.

Aturan exit tambahan mengamati cadangan base dan quote pada pool yang sama sejak entry. Keduanya harus turun minimal 15% dari snapshot entry pada observasi DEX yang lebih baru dan segar. Ambang tersebut merupakan pemicu defensif awal untuk mencoba menjual. Replay hanya menggunakan screen yang sudah tersedia sebelum posisi historis ditutup. Hasilnya 0 dari 58 posisi memicu aturan baru. Sampel ini belum mengukur sensitivitas terhadap rugpull maupun perbaikan P&L. Pada uji sintetis, penurunan 16% pada kedua cadangan disertai hilangnya rute menghasilkan perintah keluar yang tersimpan. Worker mencoba menjual seluruh posisi saat quote kembali.

## Uji eksekusi vault pada fork Solana lokal

Dua replay independen memuat bytecode Jupiter dan Whirlpool, akun pool serta lookup table dari RPC mainnet, lalu mengeksekusi transaksi vault di LiteSVM dengan saldo sintetis. Pada slot 479373278, BUY membelanjakan 1 USDC dan menerima 0,016528832 WSOL untuk vault, dengan minimum 0,016442985 WSOL. Pada slot 479372868, SELL membelanjakan 0,005 WSOL dan menerima 0,302587 USDC untuk vault, dengan minimum 0,301030 USDC. Paket BUY berukuran 793 byte dan menggunakan 167.178 compute unit. Paket SELL berukuran 965 byte dan menggunakan 259.913 compute unit. Pada kedua replay, saldo output yang tersisa di akun eksekusi VPS nol. Kedua ukuran input berbeda dan berasal dari snapshot tersendiri. Hasil ini menguji mekanisme swap, bukan P&L strategi atau fill produksi.

## Uji izin USDC dari Phantom

Pengujian lokal ABI v2 memakai wallet sintetis. Persetujuan 20 USDC mempertahankan saldo awal 60 USDC di wallet. BUY pertama mengurangi saldo dan izin sebesar 1 USDC. Setelah izin SPL dicabut, SELL atas posisi yang sudah terbuka tetap mengembalikan 1,04 USDC langsung ke wallet. Uji lain memastikan pergantian hari dan penerimaan hasil SELL tidak mengisi ulang batas pembelian.

Replay dengan bytecode dan snapshot Jupiter/Whirlpool pada slot 479373278 mendebit 1 USDC dari wallet dan mengkredit 0,016528832 WSOL ke akun posisi (793 byte, 169.428 CU). Pada snapshot terpisah di slot 479372868, SELL sebesar 0,005 WSOL mengkredit 0,302587 USDC langsung ke wallet (997 byte, 261.754 CU). Saldo output yang tertinggal di akun eksekusi VPS nol pada kedua replay.
