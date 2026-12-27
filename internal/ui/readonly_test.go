package ui

import (
	"strings"
	"testing"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
	zone "github.com/lrstanley/bubblezone"
)

func TestReadOnlyModeGuardsAndUI(t *testing.T) {
	// Not closed: NewGlobal does not replace a closed manager, and View blocks
	// on one when the test is repeated.
	zone.NewGlobal()

	m := InitialModel(true)
	m.width = 100
	m.height = 30
	m.songs = []api.Song{{ID: "s1", Title: "Song 1"}}

	if !m.readOnly {
		t.Fatal("expected readOnly to be true")
	}
	if m.discordRPC || m.notify {
		t.Fatal("expected discordRPC and notify to be disabled in readOnly mode")
	}

	if cmd := m.setQueue(0); cmd != nil {
		t.Fatal("expected setQueue to return nil in readOnly mode")
	}
	if len(m.queue) != 0 {
		t.Fatal("expected queue to remain empty in readOnly mode")
	}

	m.queue = []api.Song{{ID: "s1", Title: "Song 1"}}
	if cmd := m.playQueueIndex(0, false); cmd != nil {
		t.Fatal("expected playQueueIndex to return nil in readOnly mode")
	}
	if cmd := m.savePlayQueue(); cmd != nil {
		t.Fatal("expected savePlayQueue to return nil in readOnly mode")
	}

	if !strings.Contains(searchbarContent(m), "[Read-Only]") {
		t.Fatal("expected searchbarContent to display [Read-Only] indicator")
	}

	view := m.View()
	if strings.Contains(view, "Nothing playing") {
		t.Fatal("expected readOnly view to omit the footer")
	}

	m.showMediaPlayer = true
	if strings.Contains(m.View(), "Nothing playing") {
		t.Fatal("expected readOnly view not to render media player even if showMediaPlayer is set")
	}

	// Tab cycling should skip focusSong in readOnly mode.
	m.focus = focusMain
	m = cycleFocus(m, true)
	if m.focus != focusSearch {
		t.Fatalf("expected focus to wrap from focusMain to focusSearch in readOnly mode, got %d", m.focus)
	}

	// Queue manipulation handlers should be no-ops in readOnly mode.
	m.focus = focusMain
	m.queue = nil
	m, _ = mediaQueueNext(m)
	m, _ = mediaQueueLast(m)
	if len(m.queue) != 0 {
		t.Fatal("expected queue to remain empty after mediaQueueNext/mediaQueueLast in readOnly mode")
	}
	m = toggleQueue(m)
	if m.viewMode == viewQueue {
		t.Fatal("expected toggleQueue not to enter viewQueue in readOnly mode")
	}
	m = mediaToggleLoop(m)
	if m.loopMode != LoopNone {
		t.Fatal("expected mediaToggleLoop not to change loopMode in readOnly mode")
	}
}
