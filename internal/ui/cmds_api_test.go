package ui

import (
	"testing"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
)

func TestLyricsCacheConfigMaxSizeZeroDisablesDisk(t *testing.T) {
	cfg := lyricsCacheConfig(api.CacheLyrics{
		Dir:       "/tmp/lyrics-test",
		MaxSizeMB: 0,
	})
	if cfg.MaxDiskBytes >= 0 {
		t.Fatalf("expected negative MaxDiskBytes to disable disk cache when MaxSizeMB=0, got %d", cfg.MaxDiskBytes)
	}

	positive := lyricsCacheConfig(api.CacheLyrics{
		Dir:       "/tmp/lyrics-test",
		MaxSizeMB: 16,
	})
	if positive.MaxDiskBytes != 16<<20 {
		t.Fatalf("expected %d bytes, got %d", 16<<20, positive.MaxDiskBytes)
	}
}
