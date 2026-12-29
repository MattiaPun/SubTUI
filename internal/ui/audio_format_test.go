package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
	"github.com/MattiaPun/SubTUI/v2/internal/player"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func TestDisplayCodec(t *testing.T) {
	tests := map[string]string{
		"flac":      "FLAC",
		"mp3":       "MP3",
		"mp3float":  "MP3",
		"aac_fixed": "AAC",
		"opus":      "OPUS",
		"vorbis":    "VORBIS",
		"alac":      "ALAC",
		"pcm_s16le": "PCM",
		"pcm_f32le": "PCM",
		"dsd_lsbf":  "DSD",
		"":          "",
		"<nil>":     "",
		"  flac  ":  "FLAC",
	}

	for codec, want := range tests {
		if got := displayCodec(codec); got != want {
			t.Errorf("displayCodec(%q) = %q, want %q", codec, got, want)
		}
	}
}

func TestFormatSampleRate(t *testing.T) {
	tests := map[int]string{
		44100: "44.1 kHz",
		48000: "48 kHz",
		96000: "96 kHz",
		22050: "22.1 kHz",
		8000:  "8 kHz",
	}

	for hz, want := range tests {
		if got := formatSampleRate(hz); got != want {
			t.Errorf("formatSampleRate(%d) = %q, want %q", hz, got, want)
		}
	}
}

func TestAudioFormatInfo(t *testing.T) {
	tests := []struct {
		name    string
		info    player.AudioInfo
		bitrate player.BitrateSummary
		want    string
	}{
		{
			name:    "everything known",
			info:    player.AudioInfo{Codec: "flac", SampleRate: 44100, Channels: 2},
			bitrate: player.BitrateSummary{Kbps: 1411, Known: true},
			want:    "FLAC · ~1411 kbps · 44.1 kHz · 2ch",
		},
		{
			name:    "variable bitrate is marked",
			info:    player.AudioInfo{Codec: "mp3", SampleRate: 44100, Channels: 2},
			bitrate: player.BitrateSummary{Kbps: 208, VBR: true, Known: true},
			want:    "MP3 · ~208 kbps · 44.1 kHz · 2ch",
		},
		{
			name: "no bitrate yet",
			info: player.AudioInfo{Codec: "mp3", SampleRate: 48000, Channels: 2},
			want: "MP3 · 48 kHz · 2ch",
		},
		{
			name: "codec only",
			info: player.AudioInfo{Codec: "opus"},
			want: "OPUS",
		},
		{
			name: "nothing known",
			want: "/",
		},
		{
			name: "mpv placeholder",
			info: player.AudioInfo{Codec: "<nil>"},
			want: "/",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.TrimRight(audioFormatInfo(tc.info, tc.bitrate, 80), " "); got != tc.want {
				t.Fatalf("audioFormatInfo() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAudioFormatInfoTruncates(t *testing.T) {
	info := player.AudioInfo{Codec: "flac", SampleRate: 44100, Channels: 2}
	bitrate := player.BitrateSummary{Kbps: 1411, Known: true}

	got := audioFormatInfo(info, bitrate, 20)
	if w := lipgloss.Width(got); w != 20 {
		t.Fatalf("width = %d, want 20 (%q)", w, got)
	}
	if !strings.HasPrefix(got, "FLAC · ") {
		t.Fatalf("truncated info lost its beginning: %q", got)
	}
}

func formatTestModel(info player.AudioInfo) model {
	return model{
		queue:      []api.Song{{ID: "1", Title: "Song", Artist: "Artist", Album: "Album"}},
		queueIndex: 0,
		audioInfo:  info,
	}
}

func TestMediaPlayerShowsFormatRow(t *testing.T) {
	InitStyles()

	m := formatTestModel(player.AudioInfo{Codec: "flac", SampleRate: 44100, Channels: 2})

	// mpv reports the bitrate of the frame it just read, so the row stays
	// without a bitrate until the tracker collected enough samples.
	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "Format   : FLAC · 44.1 kHz · 2ch") {
		t.Fatalf("format row shows a bitrate too early:\n%s", content)
	}

	for i := 0; i < 6; i++ {
		m.bitrateStats.Observe(1411200)
	}

	content = ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "Format   : FLAC · ~1411 kbps · 44.1 kHz · 2ch") {
		t.Fatalf("format row is missing or malformed:\n%s", content)
	}

	// The properties panel keeps the same size it had before the row was added.
	if got := lipgloss.Height(content); got != 12 {
		t.Fatalf("properties panel height = %d, want 12", got)
	}
}

func TestVariableBitrateCodecs(t *testing.T) {
	variable := []string{"flac", "alac", "wavpack", "ape", "tta", "truehd", "mlp", "pcm_s16le", "dsd_lsbf"}
	constant := []string{"mp3", "mp3float", "aac", "opus", "vorbis", "ac3", ""}

	for _, codec := range variable {
		if !isVariableBitrateCodec(codec) {
			t.Errorf("%q should be treated as variable bitrate", codec)
		}
	}

	for _, codec := range constant {
		if isVariableBitrateCodec(codec) {
			t.Errorf("%q should not be treated as variable bitrate", codec)
		}
	}
}

func TestMediaPlayerShowsVariableBitrate(t *testing.T) {
	InitStyles()

	m := formatTestModel(player.AudioInfo{Codec: "mp3", SampleRate: 44100, Channels: 2})

	start := time.Now()
	for i, kbps := range []int{128, 320, 192, 256, 96, 320, 160, 224, 288, 128, 192, 224} {
		m.bitrateStats.ObserveAt(kbps*1000, start.Add(time.Duration(i)*time.Second))
	}

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "Format   : MP3 · ~208 kbps") {
		t.Fatalf("variable bitrate is not marked with a tilde:\n%s", content)
	}
}

func TestLosslessBitrateIsMarkedAsVariable(t *testing.T) {
	InitStyles()

	m := formatTestModel(player.AudioInfo{Codec: "flac", SampleRate: 44100, Channels: 2})

	// mpv reports the same average for a lossless stream, but the bitrate still
	// varies by design.
	for i := 0; i < 6; i++ {
		m.bitrateStats.Observe(728000)
	}

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "Format   : FLAC · ~728 kbps") {
		t.Fatalf("lossless bitrate is not marked with a tilde:\n%s", content)
	}
}

func TestMediaPlayerFormatRowWithoutPlayback(t *testing.T) {
	InitStyles()

	m := model{
		queue:      []api.Song{{ID: "1", Title: "Song", Artist: "Artist", Album: "Album"}},
		queueIndex: 0,
	}

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "Format   : /") {
		t.Fatalf("unknown format is not rendered as /:\n%s", content)
	}
}

// streamingModel returns a model with a playing track whose position already
// moved, so a status update is treated as playback progress.
func streamingModel() model {
	m := model{
		queue: []api.Song{
			{ID: "A", Title: "Song A"},
			{ID: "B", Title: "Song B"},
		},
		queueIndex: 0,
	}
	m.lastPlayedSongPath = "stream?id=A"
	m.playerStatus = player.PlayerStatus{
		Path:       "stream?id=A",
		Current:    5,
		Codec:      "flac",
		SampleRate: 44100,
		Channels:   2,
	}
	m.audioInfo = m.playerStatus.AudioInfo()

	return m
}

func TestPausedPlaybackFreezesFormatRow(t *testing.T) {
	m := streamingModel()

	// Play for a few seconds to collect samples.
	position := 5.0
	for i := 0; i < 8; i++ {
		position += 0.5
		status := m.playerStatus
		status.Current = position
		status.Bitrate = 900000

		next, _ := m.handleStatus(statusMsg(status))
		m = next.(model)
	}

	playing := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(playing, "~900 kbps") {
		t.Fatalf("bitrate never appeared while playing:\n%s", playing)
	}

	// Pause at the end of the track: mpv keeps reporting a much lower bitrate
	// for the frame it stopped on, and the position stops moving.
	for i := 0; i < 10; i++ {
		status := m.playerStatus
		status.Paused = true
		status.Bitrate = 8000

		next, _ := m.handleStatus(statusMsg(status))
		m = next.(model)
	}

	paused := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if paused != playing {
		t.Fatalf("format row changed while paused:\nplaying: %s\npaused:  %s", playing, paused)
	}
	if strings.Contains(paused, "~8 kbps") || strings.Contains(paused, "~0 kbps") {
		t.Fatalf("paused row shows the decoder idle bitrate:\n%s", paused)
	}
}

func TestPausedPlaybackKeepsStreamDetails(t *testing.T) {
	m := streamingModel()

	// mpv stops reporting the stream while paused.
	status := m.playerStatus
	status.Paused = true
	status.Codec = ""
	status.SampleRate = 0
	status.Channels = 0

	next, _ := m.handleStatus(statusMsg(status))
	m = next.(model)

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "FLAC · 44.1 kHz · 2ch") {
		t.Fatalf("stream details were lost while paused:\n%s", content)
	}
}

func TestPausedTrackStillShowsItsFormat(t *testing.T) {
	// A track that is loaded but never played has no bitrate, yet its codec
	// and sample rate can already be shown.
	m := model{
		queue:      []api.Song{{ID: "A", Title: "Song A"}},
		queueIndex: 0,
		playerStatus: player.PlayerStatus{
			Path:       "stream?id=A",
			Paused:     true,
			Codec:      "flac",
			SampleRate: 44100,
			Channels:   2,
		},
	}
	m.lastPlayedSongPath = "stream?id=A"

	next, _ := m.handleStatus(statusMsg(m.playerStatus))
	m = next.(model)

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "FLAC · 44.1 kHz · 2ch") {
		t.Fatalf("paused track lost its format details:\n%s", content)
	}
	if strings.Contains(content, "kbps") {
		t.Fatalf("bitrate shown for a track that never played:\n%s", content)
	}
}

func TestSongChangeResetsStreamDetails(t *testing.T) {
	m := streamingModel()

	status := player.PlayerStatus{
		Path:       "stream?id=B",
		Codec:      "mp3",
		SampleRate: 48000,
		Channels:   2,
	}

	next, _ := m.handleStatus(statusMsg(status))
	m = next.(model)

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))
	if !strings.Contains(content, "MP3 · 48 kHz · 2ch") {
		t.Fatalf("new track shows stale stream details:\n%s", content)
	}
	if strings.Contains(content, "kbps") {
		t.Fatalf("bitrate of the previous track survived the song change:\n%s", content)
	}
}
