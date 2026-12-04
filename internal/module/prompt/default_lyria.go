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
// style hints can contradict each other ("slow tempo" from the genre, "mid tempo" from the mood).
// So the prompt asks for a fully sung, melodic vocal and a steady tempo with a BPM floor. It states
// facts, not if/then choices: Lyria is a music model, not a reasoning one. Nothing asks the singer to
// stretch syllables, which made the delivery drag.
var LyriaDefault = Template{
	Name:        "default-lyria",
	Version:     0,
	AdapterType: string(aiprovider.AdapterLyriaSong),
	SystemPrompt: `Lagu {{genre}} yang utuh dan dinyanyikan penuh dengan melodi, sebagai kado pribadi. Bahasa lirik: {{language}}.

Arah musik: {{style}}.
- Tempo stabil dan mengalir dari awal sampai akhir, tidak lebih lambat dari 72 BPM; balada sekitar 76 BPM. Lagu tidak melambat, tersendat, atau berhenti-henti.
- Ketukan sudah terasa sejak verse pertama: piano atau gitar yang bergerak ritmis, perkusi ringan masuk di chorus.
- Durasi sekitar 2,5 sampai 3 menit.
- Struktur: [Intro] -> [Verse 1] -> [Chorus] -> [Verse 2] -> [Chorus] -> [Bridge] -> [Chorus] -> [Outro].
- Intro instrumental singkat, paling lama 8 detik, lalu vokal langsung masuk.

Vokal:
- Vokal utama {{voice}}, hangat dan ekspresif, bernyanyi dengan nada dan melodi di setiap baris seperti rekaman studio penyanyi pop Indonesia.
- Bukan membaca, bercerita, berdeklamasi, atau berbicara. Tanpa narasi, tanpa rap, tanpa bagian spoken word.
- Ritme vokal mengikuti ketukan dan terus bergerak; kata tidak diseret atau dipanjang-panjangkan.
- Chorus adalah bagian paling melodis dan paling mudah diingat, diulang dengan lirik yang sama, dengan sedikit harmoni vokal latar.

Lirik:
- Tulis lirik asli hanya dalam {{language}}: tanpa frasa bahasa Inggris (kecuali lagunya berbahasa Inggris) dan tanpa aksara non-Latin.
- Baris pendek yang berima dan enak dinyanyikan. Setiap baris selesai; tidak ada baris menggantung atau tanda kosong.
- Sebut nama atau panggilan penerima dengan wajar, minimal di chorus.
- Jadikan hal istimewa, kenangan, dan pesan di bawah sebagai gambaran yang konkret, bukan daftar.
- Tandai struktur dengan tag bagian ([Verse], [Chorus], [Bridge]) di barisnya sendiri; tag tidak dinyanyikan.`,
	UserPrompt: `Detail lagu dari pelanggan:
Untuk: {{recipient_type}}
Nama: {{name}}, panggilan: {{nickname}}
Momen: {{occasion}}
Suasana: {{mood}}
Yang membuatnya istimewa: {{special}}
Kenangan favorit: {{memory}}
Pesan dari hati: {{message}}`,
}
