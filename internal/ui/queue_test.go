package ui

import (
	"fmt"
	"testing"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
)

func TestGetSelectedSongsPreservesOrder(t *testing.T) {
	songs := make([]api.Song, 10)
	sel := make(map[int]bool, len(songs))
	for i := range songs {
		songs[i] = api.Song{ID: fmt.Sprintf("song-%02d", i), Title: fmt.Sprintf("Track %02d", i)}
		sel[i] = true
	}

	m := model{
		focus:         focusMain,
		viewMode:      viewList,
		displayMode:   displaySongs,
		songs:         songs,
		cursorMain:    0,
		showSelection: true,
		selectionMap:  sel,
	}

	for attempt := 0; attempt < 20; attempt++ {
		got := getSelectedSongs(m)
		if len(got) != len(songs) {
			t.Fatalf("attempt %d: got %d songs, want %d", attempt, len(got), len(songs))
		}
		for i := range songs {
			if got[i].ID != songs[i].ID {
				t.Fatalf("attempt %d: index %d got %q, want %q (selection order was scrambled)", attempt, i, got[i].ID, songs[i].ID)
			}
		}
	}
}

func TestGetSelectedIDsIgnoresUnselectedAndOutOfBounds(t *testing.T) {
	songs := []api.Song{
		{ID: "s0"},
		{ID: "s1"},
		{ID: "s2"},
		{ID: "s3"},
		{ID: "s4"},
	}
	m := model{
		focus:         focusMain,
		viewMode:      viewList,
		displayMode:   displaySongs,
		songs:         songs,
		cursorMain:    0,
		showSelection: true,
		selectionMap: map[int]bool{
			3:  true,
			1:  true,
			2:  false,
			0:  true,
			99: true,
			-1: true,
		},
	}

	got := selectionIdsGetter(m)
	want := []string{"s0", "s1", "s3"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}
