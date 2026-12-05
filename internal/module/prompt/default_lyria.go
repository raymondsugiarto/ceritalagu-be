package prompt

import "github.com/yourorg/music-api/internal/module/aiprovider"

// LyriaDefault is the built-in prompt for Lyria as lyrics writer (lyria_song): one call writes the
// lyrics and sings them. It follows the Lyria prompt guide (aistudio.google.com/docs/lyria-prompt-guide,
// read 2026-12-04): lead with the genre, state tempo in BPM, describe the singer, give the structure,
// and write the prompt in the language the lyrics should be in, because Lyria writes lyrics (and
// shapes pronunciation and delivery) in the language of the prompt. That is why it is Indonesian;
// an English template can be saved in the Lyria scope for English songs.
//
// Earlier songs sounded recited and dragged: the old English prompt gave no vocal direction, and the
// genre hints ask for a "slow tempo". The direction now follows a reference song the owner liked
// (analysed 2026-12-05: about 112 BPM with a relaxed half-time feel, F major, drums and a warm bass
// moving from the first line, vocal from the first second, a lyric line every two bars, energy
// rising to the bridge and the last chorus, mastered near -14 LUFS). The reference sound leads the
// prompt and the customer's genre and mood hints follow as nuance, because Lyria weighs the start of
// the prompt most and the hints say "slow tempo". Timestamps (supported by the Lyria guide) put the
// first chorus at 0:52, so the 60-second free preview reaches it. It states facts, not if/then choices:
// Lyria is a music model, not a reasoning one. Nothing asks the singer to stretch syllables.
var LyriaDefault = Template{
	Name:        "default-lyria",
	Version:     0,
	AdapterType: string(aiprovider.AdapterLyriaSong),
	SystemPrompt: `Lagu {{genre}} yang utuh dan dinyanyikan penuh dengan melodi, sebagai kado pribadi. Bahasa lirik: {{language}}.

Arah musik utama: heartfelt pop, 112 BPM dengan rasa santai (half-time), F mayor. Piano hangat dan gitar akustik yang bergerak ritmis, drum lembut tapi tegas, bass hangat yang terus mengalir, string yang menebal di chorus dan bridge. Hangat dan menyentuh, tapi terus mengalir: tidak lambat, tidak tersendat, tidak berhenti-henti. Mix rapi dan penuh seperti rilisan streaming, vokal jelas di depan.
Nuansa dari pilihan pelanggan: {{style}}.

Alur lagu, sekitar 4 menit, vokal masuk sejak detik pertama:
[0:00 - 0:09] Intro: 2 baris dinyanyikan pelan di atas piano.
[0:09 - 0:35] Verse 1: 6 baris, band masuk, masih tenang.
[0:35 - 0:52] Pre Chorus: 4 baris, energi membangun.
[0:52 - 1:26] Chorus: 8 baris, bagian paling melodis dan penuh, dengan harmoni vokal latar.
[1:26 - 1:52] Verse 2: 6 baris.
[1:52 - 2:10] Pre Chorus: 4 baris.
[2:10 - 2:44] Chorus: lirik yang sama.
[2:44 - 3:10] Bridge: 6 baris, puncak emosi, string paling tebal.
[3:10 - 3:44] Chorus: lirik yang sama, vokal paling penuh.
[3:44 - 4:00] Outro: 4 baris, meredup dengan lembut.

Vokal:
- Vokal utama {{voice}}, hangat dan ekspresif, bernyanyi dengan nada dan melodi di setiap baris seperti rekaman studio penyanyi pop Indonesia.
- Bukan membaca, bercerita, berdeklamasi, atau berbicara. Tanpa narasi, tanpa rap, tanpa bagian spoken word.
- Ritme vokal mengikuti ketukan dan terus bergerak; kata tidak diseret atau dipanjang-panjangkan.
- Chorus adalah bagian paling melodis dan paling mudah diingat, diulang dengan lirik yang sama, dengan sedikit harmoni vokal latar.

Lirik:
- Tulis lirik asli hanya dalam {{language}}: tanpa frasa bahasa Inggris (kecuali lagunya berbahasa Inggris) dan tanpa aksara non-Latin.
- Lirik bercerita seperti surat terima kasih yang dinyanyikan: tiap baris satu kalimat utuh yang mengalir (sekitar 2 bar), berima, enak dinyanyikan, tanpa baris menggantung atau tanda kosong.
- Jumlah baris tiap bagian mengikuti alur lagu di atas.
- Sebut nama atau panggilan penerima dengan wajar, minimal di chorus.
- Jadikan hal istimewa, kenangan, dan pesan di bawah sebagai gambaran yang konkret, bukan daftar; chorus berisi terima kasih dan doa untuk penerima.
- Tandai struktur dengan tag bagian ([Verse], [Pre Chorus], [Chorus], [Bridge]) di barisnya sendiri; tag tidak dinyanyikan.`,
	UserPrompt: `Detail lagu dari pelanggan:
Untuk: {{recipient_type}}
Nama: {{name}}, panggilan: {{nickname}}
Momen: {{occasion}}
Suasana: {{mood}}
Yang membuatnya istimewa: {{special}}
Kenangan favorit: {{memory}}
Pesan dari hati: {{message}}`,
}
