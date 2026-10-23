package ui

import (
	"strings"
	"testing"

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
		name   string
		status player.PlayerStatus
		want   string
	}{
		{
			name:   "everything known",
			status: player.PlayerStatus{Codec: "flac", Bitrate: 1411200, SampleRate: 44100, Channels: 2},
			want:   "FLAC · 1411 kbps · 44.1 kHz · 2ch",
		},
		{
			name:   "no bitrate yet",
			status: player.PlayerStatus{Codec: "mp3", SampleRate: 48000, Channels: 2},
			want:   "MP3 · 48 kHz · 2ch",
		},
		{
			name:   "codec only",
			status: player.PlayerStatus{Codec: "opus"},
			want:   "OPUS",
		},
		{
			name:   "nothing known",
			status: player.PlayerStatus{},
			want:   "/",
		},
		{
			name:   "mpv placeholder",
			status: player.PlayerStatus{Codec: "<nil>"},
			want:   "/",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.TrimRight(audioFormatInfo(tc.status, 80), " "); got != tc.want {
				t.Fatalf("audioFormatInfo() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAudioFormatInfoTruncates(t *testing.T) {
	status := player.PlayerStatus{Codec: "flac", Bitrate: 1411200, SampleRate: 44100, Channels: 2}

	got := audioFormatInfo(status, 20)
	if w := lipgloss.Width(got); w != 20 {
		t.Fatalf("width = %d, want 20 (%q)", w, got)
	}
	if !strings.HasPrefix(got, "FLAC · ") {
		t.Fatalf("truncated info lost its beginning: %q", got)
	}
}

func TestMediaPlayerShowsFormatRow(t *testing.T) {
	InitStyles()

	m := model{
		queue:      []api.Song{{ID: "1", Title: "Song", Artist: "Artist", Album: "Album"}},
		queueIndex: 0,
		playerStatus: player.PlayerStatus{
			Codec:      "flac",
			Bitrate:    1411200,
			SampleRate: 44100,
			Channels:   2,
		},
	}

	content := ansi.Strip(mediaPlayerSideSongContent(m, 62, 12))

	if !strings.Contains(content, "Format   : FLAC · 1411 kbps · 44.1 kHz · 2ch") {
		t.Fatalf("format row is missing or malformed:\n%s", content)
	}

	// The properties panel keeps the same size it had before the row was added.
	if got := lipgloss.Height(content); got != 12 {
		t.Fatalf("properties panel height = %d, want 12", got)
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
